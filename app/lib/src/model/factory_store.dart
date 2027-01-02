import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/factory_summary.dart'
    show FactorySignalInfo, UnreadableFactoryItem;
import '../client/event_stream.dart';
import '../client/host.dart';
import '../client/transport.dart';

export '../client/contract.g.dart' show FactorySignal;
import 'expected_checks.dart';
import 'factory_change.dart';
import 'factory_hold.dart' show CallerState;
import 'factory_priority.dart';
import 'crew_choices.dart';
import 'fleet_store.dart' show describeFailure;
import 'floor_model.dart' show isMergedToday;
import 'merge_phase.dart';
import 'merge_target.dart';
import 'plan_progress.dart';
import 'work_item_model.dart' show WorkItemSourceRefresh, commandOutcomeOf;

/// How many live items follow a default, and what a new one does to them.
typedef DefaultReach = ({int working, int waiting, int own});

/// The reads a refresh asks of one host.
///
/// They are separate flights: a slow derivation must not hold the item list,
/// its recovery tick, or another host's read behind it. The last two are the
/// multi-host factory's (design H5, H9): the lanes the home stores per host
/// and the capacity each host last reported, which is what the Floor's group by
/// host says.
enum _FactoryRead { items, statuses, health, hostSettings, capacity }

/// One host's flight for one route. At most one pass is active; a request that
/// arrives while it is active leaves one pending rerun, never a queue.
class _FactoryFlight {
  Completer<void>? done;
  bool again = false;

  bool get active => done != null;
}

/// One host lifetime, work item and current implementer. A worker hint is
/// scoped to all three: equal ids on two hosts, or a worker replaced on one,
/// never borrow another's progress read.
typedef _ProgressKey = (Host host, String itemId, String agentId);

/// One keyed progress read. Its captured version and generation say which
/// snapshot asked for it: a newer item or list must not let the answer land
/// on the row that replaced it.
class _ProgressFlight {
  const _ProgressFlight({
    required this.version,
    required this.generation,
    required this.hinted,
  });

  final int version;
  final int generation;
  final bool hinted;
}

/// How one keyed read ended: it started, must wait for a limit, or no longer
/// names a live worker and is forgotten.
enum _ProgressStart { started, wait, drop }

/// Every factory work item the app knows, per host (F6 decision 14).
///
/// It is the one reader of the item list and the only poller: a screen
/// projects from here and never fetches an item of its own. The bridge has no
/// stream for items, so the store polls — every five seconds while any item is
/// live, every minute otherwise (F6 plan 1) — and reads the item again after a
/// command answered or a version conflict.
///
/// What it polls is the summary list (contract.FactoryItemSummary): each item
/// cut down to what a list draws, closed work left out, so the read stays small
/// however long the factory has run. The poll names the last list's validator
/// and a bridge that still holds it answers 304 with no body. An item is read
/// whole only when a screen opens it ([open]); while it is open a change to it
/// refreshes the whole record, and every other change is read as the list.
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
    this._settleTimer = Timer.new,
  }) : _now = now ?? DateTime.now,
       _wait = wait ?? ((duration) => Future<void>.delayed(duration)) {
    _hosts.addListener(_hostsChanged);
    _hostsChanged();
  }

  final HostRegistry _hosts;

  /// How long a merged item says so where it was, how long its row takes to
  /// leave, and how long its arrival under Merged today is drawn.
  static const mergeSettle = Duration(seconds: 2);
  static const mergeLeave = Duration(milliseconds: 300);
  static const mergeArrive = Duration(milliseconds: 600);

  /// Merges asked for whose answer has not come back.
  final _pressed = <(String, String)>{};

  /// Items last seen still to be merged: the ones whose merge, once seen,
  /// settles rather than appearing under Merged today unannounced.
  final _unmerged = <(String, String)>{};

  /// Merges just confirmed, at the step each has reached.
  final _settling = <(String, String), MergePhase>{};
  final _settleTimers = <(String, String), Timer>{};

  /// Merges already announced, so each is said once.
  final _announcedMerging = <(String, String)>{};

  /// When a row the list no longer names was last asked about.
  final _mergeProbed = <String, DateTime>{};

  final _mergeAnnouncements = StreamController<String>.broadcast(sync: true);

  /// What to tell assistive technology about a merge: "Merging <title>" and
  /// "Merged <title>", once each.
  Stream<String> get mergeAnnouncements => _mergeAnnouncements.stream;

  /// What the store knows of each merge beyond the item itself, by host and id
  /// (`merge_phase.dart`).
  Map<(String, String), MergePhase> get mergePhases {
    final phases = <(String, String), MergePhase>{};
    for (final MapEntry(key: host, value: items) in _items.entries) {
      for (final item in items) {
        final key = (host, item.id);
        final settling = _settling[key];
        if (settling != null) {
          phases[key] = settling;
        } else if (_pressed.contains(key) || mergeBatchActive(item)) {
          phases[key] = mergeWaitsTurn(item, items)
              ? MergePhase.waiting
              : MergePhase.merging;
        }
      }
    }
    return phases;
  }

  MergePhase? mergePhaseFor(String host, String id) => mergePhases[(host, id)];

  @override
  void notifyListeners() {
    if (_disposed) return;
    _trackMerges();
    super.notifyListeners();
  }

  /// Notices merges beginning and landing, whichever read brought them.
  void _trackMerges() {
    for (final MapEntry(key: host, value: items) in _items.entries) {
      for (final item in items) {
        final key = (host, item.id);
        if (_pressed.contains(key) || mergeBatchActive(item)) {
          _unmerged.add(key);
          if (_announcedMerging.add(key)) _announce('Merging', item);
        } else if (itemIsMerged(item)) {
          if (_unmerged.remove(key)) _settle(key, item);
        } else {
          // A merge that failed, or was refused, can be asked for again.
          _announcedMerging.remove(key);
          if (item.state == 'ready') {
            _unmerged.add(key);
          } else if (item.state != 'stopping') {
            _unmerged.remove(key);
          }
        }
      }
    }
  }

  void _announce(String word, FactoryItem item) {
    final title = item.title.trim();
    _mergeAnnouncements.add('$word ${title.isEmpty ? item.id : title}');
  }

  /// Holds a just-merged row where it is, then lets it leave and arrive.
  void _settle((String, String) key, FactoryItem item) {
    _announcedMerging.remove(key);
    _announce('Merged', item);
    void step(MergePhase? phase, Duration after, void Function() then) {
      _settleTimers[key]?.cancel();
      _settleTimers[key] = _settleTimer(after, () {
        if (phase == null) {
          _settling.remove(key);
          _settleTimers.remove(key);
        } else {
          _settling[key] = phase;
          then();
        }
        notifyListeners();
      });
    }

    _settling[key] = MergePhase.merged;
    step(
      MergePhase.leaving,
      mergeSettle,
      () => step(
        MergePhase.arrived,
        mergeLeave,
        () => step(null, mergeArrive, () {}),
      ),
    );
  }

  /// Whether a row the list has stopped naming is still to be shown: it was
  /// being merged or about to be, or it merged today. A closed item leaves the
  /// list, and a merge's row must not vanish with it.
  bool _keepsForMerge(String host, FactoryItem held) {
    final key = (host, held.id);
    if (_settling.containsKey(key) || _unmerged.contains(key)) return true;
    return held.state == 'closed' && isMergedToday(held, _now());
  }

  /// How often the list is read while an item is live.
  final Duration activePoll;

  /// How often it is read when every item has finished.
  final Duration idlePoll;

  final DateTime Function() _now;
  final Future<void> Function(Duration) _wait;

  /// Times a merged row's steps; a timer, so dispose can cancel them.
  final Timer Function(Duration, void Function()) _settleTimer;

  /// The deadline of the one pending recovery tick, or null when none is
  /// armed. A refresh recomputes it from the read it just finished, so a host
  /// discovered with live work replaces an idle deadline that was armed when
  /// there were no hosts at all.
  DateTime? _nextPollAt;

  /// Invalidates a wake-up left over from a stopped or restarted store.
  int _pollEpoch = 0;
  final _items = <String, List<FactoryItem>>{};

  /// The items each host listed that this Studio could not decode, beside the
  /// readable ones. One unreadable item is one row on the Floor rather than an
  /// empty list.
  final _unreadable = <String, List<UnreadableFactoryItem>>{};

  /// The rows in [_items] that hold the whole record, as `host|id`. The list
  /// the store polls is of summaries, which carry what a list draws and not
  /// the rounds, the plan or the journal; an item is whole once it has been
  /// opened ([open]) or a command has answered with it.
  final _full = <String>{};

  /// Each item's early warnings, per host and item.
  final _signals = <String, Map<String, List<FactorySignalInfo>>>{};

  /// How many screens hold each item open, as `host|id`. An open item's whole
  /// record is kept current; every other item is read as its summary.
  final _open = <String, int>{};

  /// Open items the summary list no longer names (they closed, or were
  /// discarded), asked about once each so the screen that holds one learns
  /// what became of it, and then left as they are.
  final _openProbed = <String>{};

  /// Open items whose whole record is being read for the first time, and why a
  /// read of one failed.
  final _opening = <String>{};
  final _detailFailure = <String, String>{};

  /// The validator of the summary list last applied for each host. It is named
  /// back on the next read, and a host that still holds that list answers 304
  /// with no body.
  final _listEtags = <Host, String>{};

  /// Whether the list read asks the bridge for closed items it archives after a
  /// day (spec D3). It is off until the view that shows done or history items
  /// asks for them: the Timeline view draws merges from earlier days, which the
  /// hot list leaves out.
  bool _includeClosed = false;

  /// Sets whether the list read asks the bridge for archived closed items, as
  /// the Timeline view does when it opens and stops doing when it closes. A
  /// change drops the validator and reads the list again, so the rows of the
  /// other list are replaced rather than kept beside it.
  void includeClosed(bool include) {
    if (_includeClosed == include || _disposed) return;
    _includeClosed = include;
    _listEtags.clear();
    for (final owner in _hosts.hosts) {
      final routes = _generations.putIfAbsent(owner, () => {});
      routes[_FactoryRead.items] = (routes[_FactoryRead.items] ?? 0) + 1;
      final flight = _flights[owner]?[_FactoryRead.items];
      if (flight != null && flight.active) {
        flight.again = true;
      } else if (_started) {
        unawaited(_readFlight(owner, _FactoryRead.items));
      }
    }
  }

  /// The agents that worked the closed items the summary list leaves out, per
  /// host. They stay the factory's own agents, whether or not the item is held.
  final _closedWorkers = <String, Set<String>>{};
  // The derived status of each item, per host (legibility spec D1). It is read
  // beside the items and never merged into them: a status is what the bridge
  // derived at that read, not part of the journal record, and a host whose
  // statuses could not be read keeps the ones it had while its items stay
  // readable.
  final _statuses = <String, Map<String, FactoryItemStatus>>{};

  /// Hosts whose bridge does not serve one item's status route, per host
  /// lifetime (fast statuses spec D2). An older daemon answers the route with
  /// 404, and every change on that host is then answered by the full statuses
  /// read, as it was before the route existed.
  final _itemStatusMissing = <Host>{};

  /// One item's line applied from that item's own read, and the statuses
  /// generation the read was kicked at, per host lifetime and item. A whole
  /// statuses read started before the kick may derive from a journal that
  /// predates the change, so its map must not put the older line back when it
  /// lands: a delta at or above that read's generation is merged over it, and
  /// one below it is dropped, because a read that started later derives after
  /// the change and carries it (fast statuses spec D2).
  final _itemStatusDeltas =
      <Host, Map<String, ({FactoryItemStatus? status, int generation})>>{};

  /// The one-item status read in flight per host lifetime and item. Two frames
  /// for one item are read one after the other, so the answer to the newer
  /// change cannot land first and then be overwritten by the older one.
  final _itemStatusReads = <(Host, String), Future<void>>{};

  /// The last timeline each item served, by `host|id`. A failure keeps the
  /// answer and records why beside it; [timelineIsStale] is true only when
  /// there is an older answer left to show.
  final _timelines = <String, FactoryTimeline>{};
  final _timelineFailures = <String, String>{};

  /// The ids a Timeline screen is showing on each host lifetime. Calling
  /// [readTimelines] replaces this selection, so the ordinary item-list poll
  /// refreshes only these rows and items held open by [open].
  final _timelineShown = <Host, ({Set<String> ids, DateTime since})>{};

  /// The fixed start of each open item's twelve-hour window. Recomputing this
  /// from every poll would make every read a new range instead of an
  /// incremental refresh.
  final _openTimelineSince = <(Host, String), DateTime>{};
  static const _openTimelineWindow = Duration(hours: 12);

  /// One serial batch queue per host lifetime. Each batch starts at most four
  /// requests at once, and a later poll cannot overlap the batch before it.
  final _timelineReads = <Host, Future<void>>{};

  /// The last usage read each item served, by `host|id`; why the last read
  /// failed; whether the bridge does not serve the usage route (an older
  /// daemon, which is unavailable rather than an error); when it was read; and
  /// which reads are in flight so an open item's reads coalesce.
  final _usage = <String, FactoryItemUsage>{};
  final _usageFailures = <String, String>{};
  final _usageUnavailable = <String>{};
  final _usageReadAt = <String, DateTime>{};
  final _usageReading = <String>{};

  // How the factory's own machinery is doing, per host (legibility spec D8):
  // the scheduler, the forge's pause, the items that cannot be read, and any
  // new build waiting to load. It is read beside the statuses and kept the same
  // way: a failed read leaves what was last served, and a bridge too old to
  // answer says nothing rather than claiming a healthy factory.
  final _health = <String, FactoryHealth>{};
  // The host settings each host answered, per host: the lanes the home stores
  // per host and the agent slots that cap the host's own (multi-host factory
  // design H5, H6). It is read beside the health so the Floor's group by host
  // knows each host's lanes without the Settings section being open.
  final _hostSettings = <String, FactoryHostSettingsState>{};
  // Each host's last capacity report the home holds, per host (multi-host
  // factory design H5): the free slots, the disk above its floor and the
  // memory it has. A host that never answered is absent, never a host with no
  // room, and nothing here is measured again.
  final _hostCapacities = <String, List<FactoryHostCapacity>>{};
  final _failure = <String, String>{};
  final _loaded = <String>{};
  final _lastRead = <String, DateTime>{};
  final _conflicts = <String, String>{};

  /// Who each host says is asking, the hosts being asked, and the ones that
  /// could not say.
  final _callers = <String, Actor>{};
  final _callerReads = <String>{};
  final _callerFailed = <String>{};
  // What a command that changed nothing left on its card, per host and item,
  // with the item version it was recorded at (factory-legibility D5). A newer
  // version clears it: the line is about that answer, not about the item for
  // ever.
  final _outcomes = <String, ({int version, String text})>{};
  // Items read by their id and in no list, per host. A discarded draft leaves
  // every list (factory-authoring 1 D4) but stays readable by its id, so the
  // page a link opened is drawn from here: `byId` answers it, `items` never
  // lists it.
  final _detached = <String, Map<String, FactoryItem>>{};

  /// One generation per host object and route. A response carrying an older
  /// generation belongs to a read that a newer command or host lifetime has
  /// replaced, so it must not write over what is now on screen.
  final _generations = <Host, Map<_FactoryRead, int>>{};

  /// One flight per host object and route. Hosts are keys by identity: a read
  /// in flight when a host is forgotten may finish, but it cannot write into
  /// the host that later takes the same name.
  final _flights = <Host, Map<_FactoryRead, _FactoryFlight>>{};

  /// The fleet stream each host shares with the other stores. Wiring is keyed
  /// by the host object: a forgotten host's listener must not answer for a
  /// host later discovered under the same name.
  final _streams = <Host, _FactoryStreamWiring>{};

  /// The newest factory-item version heard from each host lifetime and item.
  /// Equal ids on two hosts do not share a version, and a replayed frame is
  /// not a new change.
  final _versions = <(Host, String), int>{};

  /// The version a changed item still owes a detail read, and the item reads
  /// already in flight. Both are keyed by host lifetime and item, so a replay
  /// from one host never borrows another host's item, and a burst of changes
  /// cannot leave an unbounded list of reads behind. More reads than the
  /// batch can run wait here; [factory_item] frames for known ids add to it
  /// and drain it as places free.
  final _wanted = <(Host, String), int>{};
  final _fetching = <(Host, String)>{};

  /// One generation per host object for writes that fold an item into the
  /// list. A command taken out before a newer one arrives must not put the
  /// older answer back when it finally answers.
  final _commandGenerations = <Host, int>{};

  /// How many hosts a route may read at once. The other hosts wait for a
  /// free place, not for the slow one that is already reading.
  static const _flightBatch = 4;

  /// How many item reads one host may have at once, and how many distinct
  /// ids may be queued before the burst is answered by one host snapshot.
  /// An ordinary version advance asks only for the item that moved; a large
  /// membership burst is a list read, not hundreds of details.
  static const _itemFlightBatch = 4;
  static const _itemBurstLimit = 32;
  Timer? _timer;

  /// What the bridge last said about each implementer's committed plan tasks,
  /// by host and item, with the worker that answered, the item version and the
  /// time it was read at.
  final _progress =
      <
        String,
        ({
          String agentId,
          int version,
          DateTime at,
          FactoryWorkerProgress? read,
        })
      >{};

  /// The one progress scheduler drains hinted keys first, then the background
  /// scan. A request arriving during a drain leaves a rescan flag rather than
  /// opening a second scheduler beside it.
  bool _progressing = false;
  bool _progressAgain = false;

  /// Hosts whose background scan was asked for. A targeted refresh adds only
  /// its own host, so a read for one host never sweeps every other host.
  final _progressPending = <Host>{};

  /// Keys the background scan found to read. Hinted keys are kept separately
  /// in [_progressDirty] and are always drained first.
  final _progressQueued = <_ProgressKey>{};

  /// How long an implementing item's commit count is trusted before it is read
  /// again: the item's version does not move while one turn commits task after
  /// task, so the count would otherwise freeze at the first read.
  static const _progressStale = Duration(seconds: 15);

  /// A worker's activity is a hint to recheck committed tasks, not a count in
  /// itself. Hints for one key in one fixed window become one progress read:
  /// the window starts at the first hint, later hints only leave the key
  /// dirty, and a key starts at most once a second. No more than two targeted
  /// reads for one host run at once; the 15-second stale check above remains
  /// the recovery when a hint is dropped by either limit.
  static const _progressWindow = Duration(milliseconds: 250);
  static const _progressInterval = Duration(seconds: 1);
  static const _progressHostBudget = 2;

  final _progressTimers = <_ProgressKey, Timer>{};
  final _progressRetryTimers = <_ProgressKey, Timer>{};
  final _progressRetryArmed = <_ProgressKey>{};
  final _progressBusy = <_ProgressKey>{};
  final _progressDirty = <_ProgressKey>{};
  final _progressStarted = <_ProgressKey, DateTime>{};
  final _progressFlights = <_ProgressKey, _ProgressFlight>{};
  final _progressHinted = <_ProgressKey>{};

  /// Whether [start] has been called: a host that appears after it is read at
  /// once, rather than at the next poll.
  bool _started = false;
  bool _disposed = false;
  int _requests = 0;

  /// The hosts the app reaches, in discovery order.
  List<String> get hosts =>
      List.unmodifiable([for (final owner in _hosts.hosts) owner.name]);

  /// Whether the hosts have been listed and [host] is not one of them, so
  /// nothing of it will ever be read.
  bool isUnknownHost(String host) =>
      _hosts.discovered && _ownerOf(host) == null;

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

  /// Counts [host]'s items for one role, over the projects not in [except].
  DefaultReach defaultReach(
    String host,
    RouteRole role, {
    Set<String> except = const {},
  }) {
    if (role == RouteRole.followUpReviewer) {
      throw ArgumentError.value(
        role,
        'role',
        'a follow-up reviewer has no host default role',
      );
    }
    var working = 0;
    var waiting = 0;
    var own = 0;
    final statuses = _statuses[host] ?? const <String, FactoryItemStatus>{};
    const ended = {'draft', 'discarded', 'closed', 'stopped', 'merged'};
    const atWork = {
      'preparing',
      'implementing',
      'repairing',
      'reviewing',
      'checking',
      'recovering',
    };
    for (final item in _items[host] ?? const <FactoryItem>[]) {
      if (ended.contains(item.state)) continue;
      if (except.contains(item.projectRoot)) continue;
      final config = item.approvals.isEmpty
          ? item.draft.config
          : item.approvals.last.config;
      final flag = role == RouteRole.implementer
          ? config.implementerFollows
          : config.reviewerFollows;
      final spec = RouteSpec.of(
        role == RouteRole.implementer
            ? config.implementerRouting
            : config.reviewerRouting,
      );
      final pool =
          ((role == RouteRole.implementer
                      ? config.implementerPool
                      : config.reviewerPool) ??
                  '')
              .trim();
      // The daemon writes `true` when a role follows the default and omits
      // the flag (Go's omitempty) when a person chose a pool or a model, so an
      // absent flag is chosen whenever the config names something; a role
      // naming nothing at all follows the default.
      final follows =
          flag ?? (spec.model.isEmpty && spec.agent.isEmpty && pool.isEmpty);
      if (!follows) {
        own++;
        continue;
      }
      final status = statuses[item.id];
      final paused = status?.held?.reason == 'paused';
      if (!paused && atWork.contains(item.state)) {
        working++;
      } else {
        waiting++;
      }
    }
    return (working: working, waiting: waiting, own: own);
  }

  Future<FactoryRouteChangeResult> _followDefaultResult(
    String host,
    RouteRole role,
    List<String> ids,
  ) {
    if (role == RouteRole.followUpReviewer) {
      throw ArgumentError.value(
        role,
        'role',
        'a follow-up reviewer has no host default role',
      );
    }
    if (ids.isEmpty) {
      throw ArgumentError.value(
        ids,
        'ids',
        'names no item to give back to the default',
      );
    }
    return changeRoutes(
      host,
      FactoryRouteChangeRequest(
        requestID: _requestID(),
        routes: FactoryRouteSet(
          implementerDefault: role == RouteRole.implementer ? true : null,
          reviewerDefault: role == RouteRole.implementer ? null : true,
        ),
        itemIDs: ids,
      ),
    );
  }

  /// Gives a role of [ids] back to the default.
  Future<RouteChangeReport> followDefault(
    String host,
    RouteRole role,
    List<String> ids,
  ) async {
    final result = await _followDefaultResult(host, role, ids);
    return RouteChangeReport.of(result);
  }

  /// Gives a role of [ids] back to the default, throwing the refusal in the
  /// daemon's words when the change did not land. A screen reads this so no
  /// widget builds a transport failure.
  ///
  /// Only the items named in [ids] are judged: the bridge fans a change out
  /// over every item on the host and counts the rest as skipped.
  Future<void> giveDefault(
    String host,
    RouteRole role,
    List<String> ids,
  ) async {
    final wanted = {for (final id in ids) id.trim()};
    final result = await _followDefaultResult(host, role, ids);
    for (final change in result.results) {
      if (!wanted.contains(change.itemID)) continue;
      if (change.outcome == 'refused') {
        final why = (change.error ?? '').trim();
        throw BridgeFailure(0, why.isEmpty ? 'The bridge refused it' : why);
      }
      if (change.outcome == 'skipped') {
        final why = (change.error ?? '').trim();
        throw BridgeFailure(
          0,
          why.isEmpty ? 'This item cannot take a route change now.' : why,
        );
      }
    }
  }

  /// The early warnings the bridge served on one item.
  List<FactorySignalInfo> signalsOf(String host, String itemId) =>
      _signals[host]?[itemId] ?? const [];

  /// The items [host]'s bridge listed that this Studio could not decode, in
  /// the bridge's order.
  List<UnreadableFactoryItem> unreadable(String host) =>
      _unreadable[host] ?? const [];

  /// One item, or null when no host has it.
  ///
  /// A discarded draft is in no list (factory-authoring 1 D4) but is readable
  /// by its id, so the rows this store read by id are answered too: that is what
  /// makes a link to a discarded item's page resolve.
  FactoryItem? byId(String host, String id) {
    for (final item in _items[host] ?? const <FactoryItem>[]) {
      if (item.id == id) return item;
    }
    return _detached[host]?[id];
  }

  /// Whether the row [byId] answers for [id] is the item's whole record: its
  /// rounds, plan and journal, not a list's summary of them. A screen that
  /// reads more than a list draws waits for this.
  bool isFull(String host, String id) => _full.contains(_key(host, id));

  /// Whether the whole record of [id] is being read for a screen that opened it.
  bool isOpening(String host, String id) => _opening.contains(_key(host, id));

  /// Why the whole record of [id] could not be read, in the bridge's words, or
  /// null.
  String? detailFailure(String host, String id) =>
      _detailFailure[_key(host, id)];

  /// Holds [id] open for a screen that shows more of it than a list does, and
  /// reads its whole record. While any screen holds it the record is kept
  /// current: a change to it refreshes the record, where every other item
  /// refreshes as its summary. Each call is matched by one [close].
  ///
  /// An item the summary list does not name (a closed one a link reaches) is
  /// read by its id and added.
  void open(String host, String id) {
    final key = _key(host, id);
    final first = !_open.containsKey(key);
    _open[key] = (_open[key] ?? 0) + 1;
    if (first) {
      final owner = _ownerOf(host);
      if (owner != null) {
        final since = _openTimelineSince.putIfAbsent((
          owner,
          id,
        ), () => _now().subtract(_openTimelineWindow).toUtc());
        // A Timeline view that also shows this item keeps its own window: the
        // item's view clips its twelve hours out of whatever the read holds, so
        // reading from the hold's start would evict the spans older than this
        // instant from the axis behind the panel (D6, D8).
        final shown = _timelineShown[owner];
        final shownSince = shown != null && shown.ids.contains(id)
            ? shown.since
            : null;
        unawaited(
          _queueTimelines(owner, {
            id: shownSince != null && shownSince.isBefore(since)
                ? shownSince
                : since,
          }),
        );
      }
      unawaited(_readUsage(host, id));
    }
    unawaited(_readOpened(host, id));
  }

  /// Releases one hold taken by [open]. The row stays until the next list
  /// read, which replaces it with its summary or, for an item that has closed,
  /// drops it. Its timeline remains cached but is no longer polled unless a
  /// Timeline screen still shows it.
  void close(String host, String id) {
    final key = _key(host, id);
    final held = _open[key] ?? 0;
    if (held > 1) {
      _open[key] = held - 1;
      return;
    }
    _open.remove(key);
    _openProbed.remove(key);
    _detailFailure.remove(key);
    final owner = _ownerOf(host);
    if (owner != null) _openTimelineSince.remove((owner, id));
  }

  /// Reads an open item's whole record again, for a screen whose read failed.
  void reread(String host, String id) {
    _detailFailure.remove(_key(host, id));
    unawaited(_readOpened(host, id));
  }

  /// Reads one open item's whole record unless the row already is that and no
  /// newer version is known.
  Future<void> _readOpened(String host, String id) async {
    final owner = _ownerOf(host);
    if (owner == null || _disposed) return;
    final key = _key(host, id);
    final held = byId(host, id);
    if (held != null &&
        _full.contains(key) &&
        held.version >= _knownVersion(owner, id)) {
      return;
    }
    if (!_opening.add(key)) return;
    _detailFailure.remove(key);
    try {
      final item = await owner.client.factoryItem(id);
      if (_disposed || !identical(_ownerOf(host), owner)) return;
      _apply(host, item, owner: owner);
      // A changed item re-reads its usage so the breakdown follows the work;
      // the in-flight guard coalesces this with the read an open starts.
      unawaited(_readUsage(host, id));
    } catch (error) {
      if (_disposed) return;
      _detailFailure[key] = error is BridgeUnreachable
          ? 'The Studio could not reach ${host == 'local' ? 'the daemon' : 'the daemon on $host'}.'
          : describeFailure(error);
    } finally {
      _opening.remove(key);
    }
    if (!_disposed) notifyListeners();
  }

  /// What [host]'s bridge derived about one item, or null when it said nothing
  /// (legibility spec D1): an older bridge, a host that has not answered yet, or
  /// a statuses read that failed while the item itself stayed readable.
  FactoryItemStatus? statusOf(String host, String id) => _statuses[host]?[id];

  /// The item's last-read timeline, or null when none has been read.
  FactoryTimeline? timelineOf(String host, String id) =>
      _timelines[_key(host, id)];

  /// Why [id]'s last timeline read failed, or null after a successful read.
  /// This also distinguishes a first-read error from an unread timeline.
  String? timelineFailure(String host, String id) =>
      _timelineFailures[_key(host, id)];

  /// Whether the timeline shown for [id] is an older answer whose refresh
  /// failed. A failed first read is an error, not a stale timeline.
  bool timelineIsStale(String host, String id) {
    final key = _key(host, id);
    return _timelines.containsKey(key) && _timelineFailures.containsKey(key);
  }

  /// Reads one item's overview from [host]'s daemon: null when that daemon
  /// does not serve the route. Nothing is kept here; the item's page holds it
  /// (`ItemOverviewStore`).
  Future<FactoryItemOverview?> readOverview(String host, String id) {
    final owner = _ownerOf(host);
    if (owner == null) {
      return Future.error(StateError('The host $host is not known.'));
    }
    return owner.client.factoryItemOverview(id);
  }

  /// What [host]'s daemon found looking for the plan's names in its target
  /// branch, or null when that daemon does not check plans.
  Future<FactoryPlanCheck?> readPlanCheck(String host, String id) {
    final owner = _ownerOf(host);
    if (owner == null) {
      return Future.error(StateError('The host $host is not known.'));
    }
    return owner.client.factoryPlanCheck(id);
  }

  /// What [host] offers as a builder or a reviewer.
  Future<CrewChoices> readCrewChoices(String host, {String? root}) {
    final owner = _ownerOf(host);
    if (owner == null) {
      return Future.error(StateError('The host $host is not known.'));
    }
    return loadCrewChoices(owner.client, root: root);
  }

  /// The last usage read for [id] on [host], or null when none has arrived.
  FactoryItemUsage? usageOf(String host, String id) => _usage[_key(host, id)];

  /// Why [id]'s last usage read failed, or null after a successful read.
  String? usageFailure(String host, String id) =>
      _usageFailures[_key(host, id)];

  /// Whether [host]'s bridge answered that it does not serve the usage route:
  /// an older daemon, whose item usage is unavailable rather than zero.
  bool usageIsUnavailable(String host, String id) =>
      _usageUnavailable.contains(_key(host, id));

  /// Whether the usage shown for [id] is an older answer whose refresh failed.
  bool usageIsStale(String host, String id) {
    final key = _key(host, id);
    return _usage.containsKey(key) && _usageFailures.containsKey(key);
  }

  /// When [id]'s held usage was read, or null when none was read.
  DateTime? usageReadAt(String host, String id) => _usageReadAt[_key(host, id)];

  /// Reads an item's usage again, for a screen whose read failed.
  void rereadUsage(String host, String id) {
    final key = _key(host, id);
    _usageFailures.remove(key);
    _usageUnavailable.remove(key);
    unawaited(_readUsage(host, id));
  }

  /// Reads one item's usage once, coalescing an in-flight read of the same
  /// item. A 404 the bridge answers for an unknown route marks the item
  /// unavailable instead of drawing a zero cost.
  Future<void> _readUsage(String host, String id) async {
    final owner = _ownerOf(host);
    if (owner == null || _disposed) return;
    final key = _key(host, id);
    if (!_usageReading.add(key)) return;
    try {
      final usage = await owner.client.factoryItemUsage(id);
      if (_disposed || !identical(_ownerOf(host), owner)) return;
      if (usage == null) {
        _usage.remove(key);
        _usageReadAt.remove(key);
        _usageFailures.remove(key);
        _usageUnavailable.add(key);
      } else {
        _usage[key] = usage;
        _usageReadAt[key] = _now().toUtc();
        _usageFailures.remove(key);
        _usageUnavailable.remove(key);
      }
    } catch (error) {
      if (_disposed || !identical(_ownerOf(host), owner)) return;
      _usageFailures[key] = describeFailure(error);
    } finally {
      _usageReading.remove(key);
    }
    if (!_disposed) notifyListeners();
  }

  /// Reads the timelines of [ids] on [host] for [since], at most four at a
  /// time, keeping each until its next read. The call notifies once after the
  /// whole batch, and individual failures leave any last good answer stale.
  ///
  /// The ids also become the host's shown Timeline selection: each ordinary
  /// store poll refreshes that selection and open items, never every item.
  /// Replacing the selection changes the rows polled; [hideTimelines] stops
  /// the Timeline screen's reads without dropping what it already read.
  Future<void> readTimelines(
    String host,
    Iterable<String> ids,
    DateTime since,
  ) async {
    final owner = _ownerOf(host);
    if (owner == null || _disposed) return;
    final shown = ids.toSet();
    final start = since.toUtc();
    _timelineShown[owner] = (ids: shown, since: start);
    await _queueTimelines(owner, {
      for (final id in shown) id: _timelineSinceFor(owner, id, start),
    });
  }

  /// Stops polling the selection a Timeline screen installed with
  /// [readTimelines]. Cached timelines and any open item's reads remain.
  void hideTimelines(String host) {
    final owner = _ownerOf(host);
    if (owner != null) _timelineShown.remove(owner);
  }

  /// Stops polling every Timeline selection, on every host lifetime: the view
  /// closed, or it is changing range and about to install the rows the new one
  /// shows. Hiding needs no list of hosts, so a host the new range leaves with
  /// no rows at all cannot keep polling the selection the old range installed.
  void hideAllTimelines() {
    _timelineShown.clear();
  }

  DateTime _timelineSinceFor(Host owner, String id, DateTime since) {
    final opened = _openTimelineSince[(owner, id)];
    if (opened != null && opened.isBefore(since)) return opened;
    return since;
  }

  /// How [host]'s factory itself is doing, or null when its bridge said nothing
  /// (legibility spec D8): an older bridge, a host that has not answered yet, or
  /// a health read that failed while the host stayed readable. A null health is
  /// "nothing to report", never "healthy", so the Floor draws no block for it.
  FactoryHealth? healthOf(String host) => _health[host];

  /// The factory settings [host] answered — the lanes the home stores per host
  /// and the agent slots that cap the host's own (multi-host factory design
  /// H5, H6) — or null before it answered.
  FactoryHostSettingsState? hostSettingsOf(String host) => _hostSettings[host];

  /// The lanes the home stores per host, from the host-settings answer of the
  /// home itself (multi-host factory design H5, decision 2). A single-host
  /// factory that never wrote per-host lanes has none: its lanes are the one
  /// setting it always had, and the Floor draws it as it always did.
  Map<String, int> get hostLanes {
    final out = <String, int>{};
    for (final name in hosts) {
      final stored = _hostSettings[name]?.settings.hostLanes;
      if (stored == null) continue;
      for (final entry in stored.entries) {
        out[entry.key] = entry.value;
      }
    }
    return out;
  }

  /// The hosts the home last reported unreachable, with when it last knew each
  /// so (multi-host factory design H7, decision 1): every host an item's
  /// status named unreachable, from the statuses the home derived itself. A
  /// host no item names is absent rather than reported reachable.
  Map<String, DateTime> get hostUnreachable {
    final out = <String, DateTime>{};
    for (final name in hosts) {
      for (final status in (_statuses[name] ?? const {}).values) {
        final reach = status.hostReach;
        if (reach == null) continue;
        final host = reach.host.trim();
        if (host.isEmpty) continue;
        final since = DateTime.tryParse(reach.since);
        if (since == null) continue;
        out[host] = since;
      }
    }
    return out;
  }

  /// Each host's last capacity report the home holds, in the order the home
  /// lists the hosts (multi-host factory design H5, decision 1, H9). The read
  /// is the home's answer: a host that never answered is absent, and nothing
  /// here is measured again.
  List<FactoryHostCapacity> get hostCapacities {
    final out = <FactoryHostCapacity>[];
    for (final name in hosts) {
      for (final cap
          in _hostCapacities[name] ?? const <FactoryHostCapacity>[]) {
        final host = cap.host ?? '';
        if (host.isNotEmpty && out.any((known) => known.host == host)) {
          continue;
        }
        out.add(cap);
      }
    }
    return List.unmodifiable(out);
  }

  /// The hold on [id]'s next step on [host], or null when nothing holds it:
  /// a daemon update draining toward a restart, or a model provider's plan
  /// window at or above the host's threshold (subscription usage plan 4). Such
  /// an item is waiting, not running. Null when the bridge said nothing, which
  /// an older one never does.
  FactoryHold? holdOf(String host, String id) => statusOf(host, id)?.held;

  /// Whether a hold keeps [id]'s next step from starting on [host]. It is any
  /// reason, not only the daemon update's: a provider whose plan is full holds
  /// an item exactly as a drain does, and neither runs anything.
  bool isHeld(String host, String id) => holdOf(host, id) != null;

  /// Every item [host]s hold, as the (host, id) pairs the models read.
  Set<(String, String)> get heldItems => {
    for (final host in hosts)
      for (final entry in (_statuses[host] ?? const {}).entries)
        if (isHeld(host, entry.key)) (host, entry.key),
  };

  /// Every item [host]s hold, with what holds it, so a screen can say which
  /// provider's window a turn waits for and when it resets.
  Map<(String, String), FactoryHold> get holds => {
    for (final host in hosts)
      for (final entry in (_statuses[host] ?? const {}).entries)
        if (entry.value.held != null) (host, entry.key): entry.value.held!,
  };

  /// The items a person's pause holds, with the bridge's words about who set
  /// it and why. A drain hold is not a pause hold: while one is in flight the
  /// status names the drain instead, and the card shows that first.
  Map<(String, String), String> get pausedItems => {
    for (final host in hosts)
      for (final entry in (_statuses[host] ?? const {}).entries)
        if (entry.value.held?.reason == 'paused')
          (host, entry.key): _holdWords(entry.value.held),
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
    final ids = <String>{for (final held in _closedWorkers.values) ...held};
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
  /// flight (a restart after a stop) asks those flights to make one fresh pass,
  /// rather than arming a second poller beside them.
  void start() {
    if (_disposed || _started) return;
    _started = true;
    if (_hasActiveFlight()) {
      for (final routes in _flights.values) {
        for (final flight in routes.values) {
          if (flight.active) flight.again = true;
        }
      }
      return;
    }
    _schedule(Duration.zero);
  }

  /// Stops polling. Reads in flight finish and are kept, but a pending rerun
  /// and the tick that was going to arm are discarded: the store cannot
  /// restart itself from an answer to a world where it was already stopped.
  void stop() {
    _started = false;
    for (final routes in _flights.values) {
      for (final flight in routes.values) {
        flight.again = false;
      }
    }
    _pollEpoch++;
    _nextPollAt = null;
    _timer?.cancel();
    _timer = null;
    _dropAllProgressWork();
  }

  /// Cancels the progress scheduler's windows and forgets its keys.
  ///
  /// The cache is kept on a stop so a stopped screen still shows the last
  /// answer; disposal takes it with the rest of the store.
  void _dropAllProgressWork({bool dropCache = false}) {
    for (final timer in _progressTimers.values) {
      timer.cancel();
    }
    for (final timer in _progressRetryTimers.values) {
      timer.cancel();
    }
    _progressTimers.clear();
    _progressRetryTimers.clear();
    _progressRetryArmed.clear();
    _progressBusy.clear();
    _progressDirty.clear();
    _progressQueued.clear();
    _progressStarted.clear();
    _progressFlights.clear();
    _progressHinted.clear();
    _progressPending.clear();
    if (dropCache) _progress.clear();
  }

  /// Reads [host]'s items now, or every host's when [host] is null.
  ///
  /// The three routes are separate flights. The future covers every read this
  /// call asked for, including the auxiliary ones, but a slow status never
  /// holds the item list: the list's own pass arms the recovery tick as soon
  /// as it completes. A request for one host stays with that host.
  Future<void> refresh([String? host]) async {
    if (_disposed) return;
    final owners = <Host>[];
    if (host == null) {
      owners.addAll(_hosts.hosts);
    } else {
      final owner = _ownerOf(host);
      if (owner != null) owners.add(owner);
    }
    await Future.wait([
      for (final route in _FactoryRead.values) _readRoute(route, owners),
    ]);
  }

  Future<void> _readRoute(_FactoryRead route, List<Host> owners) async {
    // Four hosts at a time per route: a slow derivation on one host does not
    // put the same route on the hosts behind it into its queue.
    for (var start = 0; start < owners.length; start += _flightBatch) {
      final end = start + _flightBatch < owners.length
          ? start + _flightBatch
          : owners.length;
      final batch = owners.sublist(start, end);
      await Future.wait([for (final owner in batch) _readFlight(owner, route)]);
      if (_disposed) return;
    }
    if (route != _FactoryRead.items) return;
    // Timelines, progress and the recovery tick follow the list pass, not the
    // whole refresh: a derived status still being read cannot defer them.
    // Timeline reads are their own bounded batches and never hold the list.
    for (final owner in owners) {
      unawaited(_refreshShownTimelines(owner));
    }
    unawaited(_readProgress(owners));
    if (_started) _schedule(hasActiveItems ? activePoll : idlePoll);
  }

  bool _hasActiveFlight() => _flights.values.any(
    (routes) => routes.values.any((flight) => flight.active),
  );

  /// The flight for one host and route. A request that arrives while a pass is
  /// running leaves one pending rerun and waits for that pass; it never opens
  /// a second request to the same route.
  Future<void> _readFlight(Host owner, _FactoryRead route) {
    if (_disposed || !_isLiveHost(owner)) return Future<void>.value();
    final routes = _flights.putIfAbsent(owner, () => {});
    final flight = routes.putIfAbsent(route, () => _FactoryFlight());
    if (flight.active) {
      flight.again = true;
      return flight.done!.future;
    }
    final done = Completer<void>();
    flight.done = done;
    unawaited(_runFlight(owner, route, flight, done));
    return done.future;
  }

  Future<void> _runFlight(
    Host owner,
    _FactoryRead route,
    _FactoryFlight flight,
    Completer<void> done,
  ) async {
    try {
      do {
        flight.again = false;
        try {
          await _readOnce(owner, route);
        } catch (_) {
          // Each route keeps the last good answer on failure; a flight must
          // still finish so a caller waiting for this pass is released.
        }
      } while (!_disposed && flight.again && _isLiveHost(owner));
    } finally {
      final routes = _flights[owner];
      if (routes != null && identical(routes[route], flight)) {
        routes.remove(route);
        if (routes.isEmpty) _flights.remove(owner);
      }
      flight.done = null;
      flight.again = false;
      if (!done.isCompleted) done.complete();
    }
  }

  Future<void> _readOnce(Host owner, _FactoryRead route) async {
    if (_disposed || !_isLiveHost(owner)) return;
    final generation = _nextGeneration(owner, route);
    switch (route) {
      case _FactoryRead.items:
        await _readItems(owner, generation);
        break;
      case _FactoryRead.statuses:
        await _readStatuses(owner, generation);
        break;
      case _FactoryRead.health:
        await _readHealth(owner, generation);
        break;
      case _FactoryRead.hostSettings:
        await _readHostSettings(owner, generation);
        break;
      case _FactoryRead.capacity:
        await _readHostCapacity(owner, generation);
        break;
    }
  }

  int _nextGeneration(Host owner, _FactoryRead route) {
    final routes = _generations.putIfAbsent(owner, () => {});
    final generation = (routes[route] ?? 0) + 1;
    routes[route] = generation;
    return generation;
  }

  int _generationOf(Host owner, _FactoryRead route) =>
      _generations[owner]?[route] ?? 0;

  /// The host's item-generation fence. A read that captured this before a
  /// membership change or an applied item must not write an older snapshot
  /// over what the newer change put on screen.
  int _membershipGeneration(Host owner) =>
      _generationOf(owner, _FactoryRead.items);

  /// Moves the item generation without asking for another pass. A detail that
  /// applied already holds the newer truth; a list still in flight from before
  /// it describes a snapshot that no longer applies and is discarded.
  void _bumpMembership(Host owner) {
    final routes = _generations.putIfAbsent(owner, () => {});
    routes[_FactoryRead.items] = (routes[_FactoryRead.items] ?? 0) + 1;
  }

  /// Whether [owner] is still the host in the registry, not a lifetime the
  /// app forgot and later replaced under the same name.
  bool _isCurrentOwner(Host owner) =>
      !_disposed &&
      _isLiveHost(owner) &&
      identical(_ownerOf(owner.name), owner);

  int _nextCommandGeneration(Host owner) {
    final generation = (_commandGenerations[owner] ?? 0) + 1;
    _commandGenerations[owner] = generation;
    return generation;
  }

  /// A write's answer belongs to the host and command that issued it. A later
  /// command moves the generation on, so the earlier answer cannot put its
  /// older item back when it eventually arrives.
  bool _isCurrentWrite(Host owner, int generation) =>
      !_disposed &&
      _isLiveHost(owner) &&
      identical(_ownerOf(owner.name), owner) &&
      _commandGenerations[owner] == generation;

  /// A response is only applied while its host is still the one in the
  /// registry and no newer read (or command) has moved this route on.
  bool _isCurrent(Host owner, _FactoryRead route, int generation) =>
      !_disposed &&
      _isLiveHost(owner) &&
      identical(_ownerOf(owner.name), owner) &&
      _generationOf(owner, route) == generation;

  bool _isLiveHost(Host owner) {
    for (final host in _hosts.hosts) {
      if (identical(host, owner)) return true;
    }
    return false;
  }

  /// A command or a live read answered with a newer item: anything already in
  /// flight for this host describes a snapshot that no longer applies.
  void _invalidateFlights(Host? owner) {
    if (owner == null) return;
    final routes = _generations.putIfAbsent(owner, () => {});
    for (final route in _FactoryRead.values) {
      routes[route] = (routes[route] ?? 0) + 1;
    }
    // A command folds one item into the list. If a list is already being
    // read, that snapshot was taken before the command and must be discarded;
    // one fresh pass then brings unrelated changes in too. The caller of that
    // pass stays attached to it, so one pending rerun is enough.
    final list = _flights[owner]?[_FactoryRead.items];
    if (list != null && list.active) list.again = true;
  }

  Future<void> _readItems(Host owner, int generation) async {
    final name = owner.name;
    var changed = true;
    try {
      final read = await owner.client.factoryItemSummaries(
        etag: _listEtags[owner],
        includeClosed: _includeClosed,
      );
      if (!_isCurrent(owner, _FactoryRead.items, generation)) return;
      if (read.unchanged) {
        // The bridge still holds the list this store applied: no row moved,
        // so there is nothing to merge and nothing for a screen to redraw.
        changed = _failure.containsKey(name) || !_loaded.contains(name);
      } else {
        _mergeSummaries(owner, read.items);
        _signals[name] = read.signals;
        _unreadable[name] = read.unreadable;
        _closedWorkers[name] = read.closedWorkerIDs;
        if (read.etag.isEmpty) {
          _listEtags.remove(owner);
        } else {
          _listEtags[owner] = read.etag;
        }
      }
      _loaded.add(name);
      _lastRead[name] = _now();
      _failure.remove(name);
    } catch (error) {
      if (!_isCurrent(owner, _FactoryRead.items, generation)) return;
      // A failed snapshot leaves the rows it had: a host being away is not a
      // claim its work items went away. Work waiting for details is dropped
      // too; recovery is the next poll, not an immediate retry loop.
      _dropWanted(owner);
      // An answer that never came is said in plain words naming the daemon,
      // not as the platform's own message ("TypeError: Failed to fetch").
      _failure[name] = error is BridgeUnreachable
          ? 'The Studio could not reach ${name == 'local' ? 'the daemon' : 'the daemon on $name'} '
                'to load the factory.'
          : describeFailure(error);
    }
    // The list is what the screens draw. Publish what answered before the
    // derived routes are done; a failure says why without claiming the items
    // went away.
    if (changed && !_disposed && _isLiveHost(owner)) notifyListeners();
  }

  /// Folds one summary list into [owner]'s rows.
  ///
  /// The list is the authoritative membership, but it is a snapshot: a detail
  /// or a command that landed after it asked has already put a newer row on
  /// screen. Keep that row until a snapshot taken after it arrives; never move
  /// an item back to an older version.
  ///
  /// A row that is whole and as new as its summary stays whole. A whole row
  /// that an open screen holds, and whose summary is newer, stays on screen
  /// while its whole record is read again; every other row becomes the summary.
  /// An item the list no longer names has closed or been discarded: it is
  /// dropped unless a screen holds it open, which is then asked about it once.
  void _mergeSummaries(Host owner, List<FactoryItem> summaries) {
    final name = owner.name;
    final previous = _items[name] ?? const <FactoryItem>[];
    final heldRows = <String, FactoryItem>{
      for (final item in previous) item.id: item,
    };
    final next = <FactoryItem>[];
    final reread = <String, int>{};
    final named = <String>{};
    for (final item in summaries) {
      named.add(item.id);
      final held = heldRows[item.id];
      final key = _key(name, item.id);
      if (held != null && held.version > item.version) {
        next.add(held);
        continue;
      }
      _rememberVersion(owner, item.id, item.version);
      if (held != null && _full.contains(key)) {
        if (held.version == item.version) {
          next.add(held);
          continue;
        }
        if (_open.containsKey(key)) {
          next.add(held);
          reread[item.id] = item.version;
          continue;
        }
        _full.remove(key);
      }
      next.add(item);
      // A newer version has moved past whatever a command answered, so the
      // line it left describes an answer that no longer applies
      // (factory-legibility D5).
      final outcome = _outcomes[key];
      if (outcome != null && item.version > outcome.version) {
        _outcomes.remove(key);
      }
    }
    final probe = <String>[];
    for (final held in previous) {
      if (named.contains(held.id)) continue;
      final key = _key(name, held.id);
      if (_open.containsKey(key)) {
        next.add(held);
        if (_openProbed.add(key)) probe.add(held.id);
      } else if (_keepsForMerge(name, held)) {
        next.add(held);
        final asked = _mergeProbed[key];
        if (held.state != 'closed' &&
            (asked == null || _now().difference(asked) >= activePoll)) {
          _mergeProbed[key] = _now();
          probe.add(held.id);
        }
      } else {
        _full.remove(key);
      }
    }
    _items[name] = List.unmodifiable(next);
    for (final item in next) {
      final before = heldRows[item.id];
      if (before != null) _noteProgressItem(owner, before, item);
    }
    for (final entry in reread.entries) {
      _wantDetail(owner, entry.key, entry.value);
    }
    for (final id in probe) {
      final held = heldRows[id];
      if (held != null) _wantDetail(owner, id, held.version);
    }
  }

  Future<void> _readStatuses(Host owner, int generation) async {
    try {
      final statuses = await owner.client.factoryStatuses();
      if (!_isCurrent(owner, _FactoryRead.statuses, generation)) return;
      final deltas = _itemStatusDeltas[owner];
      if (deltas == null || deltas.isEmpty) {
        _statuses[owner.name] = statuses;
      } else {
        // An item read on its own while this read was in flight changed after
        // this derivation began, so its line is newer than anything this map
        // can carry and is merged over it. A delta this read started after is
        // the other way round: this read was derived from a journal that
        // already held its change, so its map is the newer answer.
        final merged = {...statuses};
        final superseded = <String>[];
        for (final entry in deltas.entries) {
          if (entry.value.generation < generation) {
            superseded.add(entry.key);
            continue;
          }
          final status = entry.value.status;
          if (status == null) {
            merged.remove(entry.key);
          } else {
            merged[entry.key] = status;
          }
        }
        for (final id in superseded) {
          deltas.remove(id);
        }
        _statuses[owner.name] = Map.unmodifiable(merged);
        if (deltas.isEmpty) _itemStatusDeltas.remove(owner);
      }
      notifyListeners();
    } catch (_) {
      // Kept as it was: an outage says nothing about what was last derived.
    }
  }

  /// Reads one changed item's status after the item itself was read (fast
  /// statuses spec D2).
  ///
  /// Two changes to one item are read one after the other, in the order the
  /// frames arrived: the newer answer is the one that is applied last, so a
  /// slow read of an older version cannot undo a fast read of a newer one.
  Future<void> _readItemStatus(Host owner, String id) {
    final key = (owner, id);
    final previous = _itemStatusReads[key];
    late final Future<void> current;
    current = (previous ?? Future<void>.value())
        .then((_) => _fetchItemStatus(owner, id))
        .whenComplete(() {
          if (identical(_itemStatusReads[key], current)) {
            _itemStatusReads.remove(key);
          }
        });
    _itemStatusReads[key] = current;
    return current;
  }

  /// Reads one item's status and applies it under the fences the whole
  /// statuses read holds.
  ///
  /// It follows a detail read instead of the whole statuses read. The bridge
  /// derives one item in a moment where every item on a busy factory takes tens
  /// of seconds, and a change that waited for the whole read left the Floor's
  /// row in its old section for a minute or more while the item's own dot had
  /// already moved.
  ///
  /// A bridge that does not serve the route — an older daemon — answers 404,
  /// and that host is remembered as such: its changes are answered by the full
  /// statuses read, which stays the way that host's statuses move.
  Future<void> _fetchItemStatus(Host owner, String id) async {
    final name = owner.name;
    if (!_isCurrentOwner(owner)) return;
    // The whole statuses read that is newest when this one is kicked. If one is
    // in flight it may have derived from a journal that predates the change, so
    // this answer is kept beside it and merged over it. If one starts after
    // this point, it derives from a journal that holds the change, which makes
    // its map the newer answer and this one moot.
    final generation = _generationOf(owner, _FactoryRead.statuses);
    if (!_itemStatusMissing.contains(owner)) {
      final FactoryItemStatusRead read;
      try {
        read = await owner.client.factoryItemStatus(id);
      } catch (_) {
        // A status read that failed says nothing new: the item keeps the status
        // it had, and the poll is the recovery.
        return;
      }
      if (!_isCurrentOwner(owner)) return;
      if (_generationOf(owner, _FactoryRead.statuses) != generation) return;
      if (!read.routeMissing) {
        final held = _statuses[name] ?? const <String, FactoryItemStatus>{};
        final status = read.status;
        // The line replaces this item's entry alone: every other item's status
        // is what the last read derived, and one item's change says nothing
        // about them. An item with no status line (a discarded draft) has no
        // entry either, which the full read omits for the same reason.
        final next = {...held};
        if (status == null) {
          next.remove(id);
        } else {
          next[id] = status;
        }
        _statuses[name] = Map.unmodifiable(next);
        _itemStatusDeltas.putIfAbsent(owner, () => {})[id] = (
          status: status,
          generation: generation,
        );
        notifyListeners();
        return;
      }
      _itemStatusMissing.add(owner);
    }
    await _readRoute(_FactoryRead.statuses, [owner]);
  }

  Future<void> _readHealth(Host owner, int generation) async {
    try {
      final health = await owner.client.factoryHealth();
      if (!_isCurrent(owner, _FactoryRead.health, generation)) return;
      if (health == null) {
        _health.remove(owner.name);
      } else {
        _health[owner.name] = health;
      }
      notifyListeners();
    } catch (_) {
      // Kept as it was: a health read that failed says nothing new.
    }
  }

  /// Reads one host's factory settings: the home's answer names the lanes it
  /// stores per host, and a worker host's own answer names its own slots
  /// (multi-host factory design H5, H6). A bridge too old to serve the route,
  /// or a read that failed, keeps what was last read.
  Future<void> _readHostSettings(Host owner, int generation) async {
    try {
      final state = await owner.client.factoryHostSettings();
      if (!_isCurrent(owner, _FactoryRead.hostSettings, generation)) return;
      _hostSettings[owner.name] = state;
      notifyListeners();
    } catch (_) {
      // Kept as it was: a host-settings read that failed says nothing new.
    }
  }

  /// Reads each host's last capacity report the home holds (multi-host
  /// factory design H5, H9). A read that failed keeps what was last read,
  /// because a host that answered before is never shown as a host with no room.
  Future<void> _readHostCapacity(Host owner, int generation) async {
    try {
      final capacities = await owner.client.factoryHostCapacities();
      if (!_isCurrent(owner, _FactoryRead.capacity, generation)) return;
      _hostCapacities[owner.name] = capacities;
      notifyListeners();
    } catch (_) {
      // Kept as it was: a capacity read that failed says nothing new.
    }
  }

  /// Reads only the rows a Timeline screen or an open item currently shows.
  /// The selection's original window is retained rather than moved with now.
  Future<void> _refreshShownTimelines(Host owner) {
    if (!_isCurrentOwner(owner)) return Future<void>.value();
    final requests = <String, DateTime>{};
    final shown = _timelineShown[owner];
    if (shown != null) {
      for (final id in shown.ids) {
        requests[id] = _timelineSinceFor(owner, id, shown.since);
      }
    }
    for (final entry in _openTimelineSince.entries) {
      if (!identical(entry.key.$1, owner)) continue;
      final id = entry.key.$2;
      // An item the Timeline view also shows keeps whichever window starts
      // earlier. The open view clips its own twelve hours out of what the read
      // holds (`floorTimelineTotals`), while the view's axis needs the whole
      // range: taking the later window here would narrow a held 3 d timeline to
      // twelve hours and evict the spans the axis is drawing (D6, D8).
      final shownSince = requests[id];
      if (shownSince != null && !entry.value.isBefore(shownSince)) continue;
      requests[id] = entry.value;
    }
    return _queueTimelines(owner, requests);
  }

  /// Serializes one host's batches, each of which has four requests in flight
  /// at most. A late answer is fenced by its Host object, not just its name.
  Future<void> _queueTimelines(Host owner, Map<String, DateTime> requests) {
    if (requests.isEmpty || !_isCurrentOwner(owner)) {
      return Future<void>.value();
    }
    final previous = _timelineReads[owner];
    late final Future<void> current;
    current = (previous ?? Future<void>.value())
        .then((_) => _readTimelineBatch(owner, requests))
        .whenComplete(() {
          if (identical(_timelineReads[owner], current)) {
            _timelineReads.remove(owner);
          }
        });
    _timelineReads[owner] = current;
    return current;
  }

  Future<void> _readTimelineBatch(
    Host owner,
    Map<String, DateTime> requests,
  ) async {
    if (!_isCurrentOwner(owner)) return;
    final entries = requests.entries.toList(growable: false);
    for (var start = 0; start < entries.length; start += 4) {
      final end = start + 4 < entries.length ? start + 4 : entries.length;
      await Future.wait([
        for (final entry in entries.sublist(start, end))
          _readTimeline(owner, entry.key, entry.value),
      ]);
      if (!_isCurrentOwner(owner)) return;
    }
    // One batch is one redraw, however many rows answered or failed.
    notifyListeners();
  }

  Future<void> _readTimeline(Host owner, String id, DateTime since) async {
    final key = _key(owner.name, id);
    final previous = _timelines[key];
    final incremental = previous != null && _sameTimelineRange(previous, since);
    final askSince = incremental
        ? _nextTimelineSince(previous) ?? since
        : since;
    try {
      final read = await owner.client.factoryTimeline(id, since: askSince);
      if (!_isCurrentOwner(owner)) return;
      _timelines[key] = incremental ? _mergeTimelines(previous, read) : read;
      _timelineFailures.remove(key);
    } catch (error) {
      if (!_isCurrentOwner(owner)) return;
      // The last good timeline remains visible; its age and this failure are
      // what let a screen call it stale rather than claiming it disappeared.
      _timelineFailures[key] = describeFailure(error);
    }
  }

  static bool _sameTimelineRange(FactoryTimeline held, DateTime since) {
    final start = DateTime.tryParse(held.since);
    return start != null && start.toUtc().isAtSameMomentAs(since.toUtc());
  }

  /// The next read starts at the earliest still-open span. With none open it
  /// starts where the last answer ended, so all closed spans stay cached.
  static DateTime? _nextTimelineSince(FactoryTimeline held) {
    DateTime? earliest;
    for (final span in held.spans) {
      if (!_timelineSpanIsOpen(span)) continue;
      final start = DateTime.tryParse(span.start)?.toUtc();
      if (start == null) continue;
      if (earliest == null || start.isBefore(earliest)) earliest = start;
    }
    return earliest ?? DateTime.tryParse(held.until)?.toUtc();
  }

  /// Overlays an incremental answer on the spans already held. Start and kind
  /// identify a span; the new answer's until moves the right edge, while since
  /// remains the original window's left edge. Totals come from the merged,
  /// clipped spans rather than adding the two answers' overlapping totals.
  static FactoryTimeline _mergeTimelines(
    FactoryTimeline held,
    FactoryTimeline read,
  ) {
    final since = DateTime.tryParse(held.since)?.toUtc();
    final until = DateTime.tryParse(read.until)?.toUtc();
    // An older daemon's empty answer has no window to merge into.
    if (since == null || until == null) return read;
    final bySpan = <(String, String), FactoryTimelineSpan>{
      for (final span in held.spans) (_spanStartKey(span), span.kind): span,
      for (final span in read.spans) (_spanStartKey(span), span.kind): span,
    };
    final spans = <FactoryTimelineSpan>[];
    final totals = <String, int>{};
    for (final span in bySpan.values) {
      final clipped = _clipTimelineSpan(span, since, until);
      if (clipped == null) continue;
      spans.add(clipped);
      final start = DateTime.parse(clipped.start).toUtc();
      final end = _timelineSpanIsOpen(clipped)
          ? until
          : DateTime.parse(clipped.end).toUtc();
      final seconds = end.difference(start).inSeconds;
      if (seconds > 0) {
        totals[clipped.kind] = (totals[clipped.kind] ?? 0) + seconds;
      }
    }
    spans.sort((left, right) {
      final byStart = DateTime.parse(left.start)
          .compareTo(DateTime.parse(right.start));
      if (byStart != 0) return byStart;
      final leftOpen = _timelineSpanIsOpen(left);
      final rightOpen = _timelineSpanIsOpen(right);
      if (leftOpen != rightOpen) return leftOpen ? 1 : -1;
      if (!leftOpen) {
        final byEnd = DateTime.parse(left.end)
            .compareTo(DateTime.parse(right.end));
        if (byEnd != 0) return byEnd;
      }
      return left.kind.compareTo(right.kind);
    });
    return FactoryTimeline(
      itemID: read.itemID,
      since: held.since,
      until: read.until,
      spans: List.unmodifiable(spans),
      totals: Map.unmodifiable(totals),
    );
  }

  static String _spanStartKey(FactoryTimelineSpan span) =>
      DateTime.tryParse(span.start)?.toUtc().toIso8601String() ?? span.start;

  static bool _timelineSpanIsOpen(FactoryTimelineSpan span) {
    final end = DateTime.tryParse(span.end);
    return end != null && end.year == 1;
  }

  static FactoryTimelineSpan? _clipTimelineSpan(
    FactoryTimelineSpan span,
    DateTime since,
    DateTime until,
  ) {
    final originalStart = DateTime.parse(span.start).toUtc();
    final open = _timelineSpanIsOpen(span);
    final originalEnd = open ? null : DateTime.parse(span.end).toUtc();
    final start = originalStart.isBefore(since) ? since : originalStart;
    final end = originalEnd != null && originalEnd.isAfter(until)
        ? until
        : originalEnd;
    if (open) {
      if (!until.isAfter(start)) return null;
    } else if (end == null || !end.isAfter(start)) {
      return null;
    }
    if (start.isAtSameMomentAs(originalStart) &&
        (open || end!.isAtSameMomentAs(originalEnd!))) {
      return span;
    }
    return FactoryTimelineSpan(
      kind: span.kind,
      start: start.toIso8601String(),
      end: open ? span.end : end!.toIso8601String(),
      effectID: span.effectID,
      decisionID: span.decisionID,
    );
  }

  /// What the bridge last said about how many of [id]'s plan tasks its
  /// implementer has committed, or null when it has not been asked, could not
  /// say, or the item has no implementer to ask about.
  FactoryWorkerProgress? progressOf(String host, String id) =>
      _progress[_key(host, id)]?.read;

  /// Whether [item] has plan-task progress worth reading: it is under way, has
  /// an implementer, and its plan names tasks to count.
  bool _wantsProgress(FactoryItem item) {
    if (item.state == 'closed' ||
        item.state == 'stopped' ||
        item.state == 'discarded') {
      return false;
    }
    if (item.state == 'draft' || item.state == 'queued') return false;
    if (!item.workers.any((w) => w.role == 'implementer')) return false;
    return planTaskNumbers(planOf(item)).isNotEmpty;
  }

  /// Whether this item is one whose count may be rechecked on a worker hint.
  /// A reviewing item still gets its one background read, but only an item the
  /// implementer is actually working on is refreshed by activity frames.
  bool _isLiveProgress(FactoryItem item) =>
      item.state == 'implementing' || item.state == 'repairing';

  /// The implementer whose retained checkout answers this item's progress.
  String? _implementerId(FactoryItem item) {
    for (final worker in item.workers) {
      if (worker.role == 'implementer' && worker.agentID.isNotEmpty) {
        return worker.agentID;
      }
    }
    return null;
  }

  /// Whether the background scan still owes this key a read: a different
  /// worker, a newer version or an expired live reading all make it owed.
  bool _needsProgressRead(Host owner, FactoryItem item, _ProgressKey key) {
    final held = _progress[_key(owner.name, item.id)];
    if (held == null ||
        held.agentId != key.$3 ||
        held.version != item.version) {
      return true;
    }
    return _isLiveProgress(item) &&
        _now().difference(held.at) >= _progressStale;
  }

  /// Queues one keyed progress read. Hinted keys are requested: they become
  /// dirty, take priority over the background scan and stay dirty while that
  /// key is in flight so the completion drains one trailing read. A background
  /// key is queued only when its last reading is missing, stale or belongs to
  /// another worker.
  void _queueProgress(
    Host owner,
    FactoryItem item, {
    bool hinted = false,
    bool priority = false,
  }) {
    if (_disposed || !_isCurrentOwner(owner) || !_wantsProgress(item)) return;
    if (hinted && !_isLiveProgress(item)) return;
    final agentId = _implementerId(item);
    if (agentId == null) return;
    final key = (owner, item.id, agentId);
    if (priority) {
      if (hinted) _progressHinted.add(key);
      _progressQueued.remove(key);
      _progressDirty.add(key);
      return;
    }
    if (_progressBusy.contains(key) ||
        _progressDirty.contains(key) ||
        _progressQueued.contains(key)) {
      return;
    }
    if (!_needsProgressRead(owner, item, key)) return;
    _progressQueued.add(key);
  }

  /// An item was replaced: a retired implementer's queued, hinted and in-flight
  /// work is forgotten, and the new worker is requested at once.
  void _noteProgressItem(Host owner, FactoryItem? previous, FactoryItem next) {
    if (_disposed || !_isCurrentOwner(owner)) return;
    final oldAgent = previous == null ? null : _implementerId(previous);
    final newAgent = _implementerId(next);
    if (!_wantsProgress(next)) {
      if (oldAgent != null) {
        _forgetProgressKey((owner, next.id, oldAgent), dropCache: true);
      }
      return;
    }
    if (newAgent == null) return;
    if (oldAgent != null && oldAgent != newAgent) {
      _forgetProgressKey((owner, next.id, oldAgent), dropCache: true);
    }
    if (oldAgent != newAgent ||
        previous == null ||
        previous.version != next.version) {
      _queueProgress(owner, next, priority: true);
      _drainProgress();
    }
  }

  /// Forgets one retired key, cancelling its windows and retry and discarding
  /// an in-flight answer's owner. Only a replaced worker's own cached reading
  /// is dropped; a newer version keeps the last known count until its recheck.
  void _forgetProgressKey(_ProgressKey key, {bool dropCache = false}) {
    _progressTimers.remove(key)?.cancel();
    _progressRetryTimers.remove(key)?.cancel();
    _progressRetryArmed.remove(key);
    _progressBusy.remove(key);
    _progressDirty.remove(key);
    _progressQueued.remove(key);
    _progressStarted.remove(key);
    _progressFlights.remove(key);
    _progressHinted.remove(key);
    if (dropCache) {
      final cacheKey = _key(key.$1.name, key.$2);
      final held = _progress[cacheKey];
      if (held != null && held.agentId == key.$3) _progress.remove(cacheKey);
    }
  }

  /// Expands requested host scans into keyed reads. Only [owners] are scanned:
  /// a targeted refresh never sweeps every other host's workers.
  Future<void> _readProgress(Iterable<Host> owners) async {
    if (_disposed) return;
    _progressPending.addAll(owners.where(_isLiveHost));
    _drainProgress();
  }

  void _expandProgressPending() {
    final batch = _progressPending.toList();
    _progressPending.clear();
    for (final owner in batch) {
      if (_disposed) return;
      if (!_isLiveHost(owner)) continue;
      for (final item in List.of(_items[owner.name] ?? const <FactoryItem>[])) {
        if (_disposed) return;
        _queueProgress(owner, item);
      }
    }
  }

  /// The one progress scheduler. Requested hints drain before the background
  /// scan; a key starts at most once a second and a host runs at most two
  /// targeted reads at once. Keys held back by either limit stay queued, and
  /// the completion of any read drains them again.
  void _drainProgress() {
    if (_disposed) return;
    if (_progressing) {
      _progressAgain = true;
      return;
    }
    _progressing = true;
    try {
      do {
        _progressAgain = false;
        _expandProgressPending();
        final active = <Host, int>{};
        for (final key in _progressBusy) {
          active[key.$1] = (active[key.$1] ?? 0) + 1;
        }
        for (final key in _progressDirty.toList()) {
          if (_disposed) return;
          final result = _tryStartProgress(key, active);
          if (result == _ProgressStart.drop) _forgetProgressKey(key);
        }
        for (final key in _progressQueued.toList()) {
          if (_disposed) return;
          if (!_progressQueued.contains(key)) continue;
          final result = _tryStartProgress(key, active);
          if (result == _ProgressStart.drop) _forgetProgressKey(key);
        }
      } while (_progressAgain && !_disposed);
    } finally {
      _progressing = false;
    }
  }

  /// Starts one key if the scheduler has room. A key already in flight stays
  /// dirty for its completion; a key inside its one-second window gets a retry
  /// at the deadline instead of a second request.
  _ProgressStart _tryStartProgress(_ProgressKey key, Map<Host, int> active) {
    final owner = key.$1;
    if (_disposed || !_isCurrentOwner(owner)) return _ProgressStart.drop;
    if (_progressBusy.contains(key)) return _ProgressStart.wait;
    if ((active[owner] ?? 0) >= _progressHostBudget) {
      return _ProgressStart.wait;
    }
    final started = _progressStarted[key];
    if (started != null && _now().difference(started) < _progressInterval) {
      _armProgressRetry(key);
      return _ProgressStart.wait;
    }
    final item = byId(owner.name, key.$2);
    final hinted = _progressHinted.contains(key);
    if (item == null ||
        !_wantsProgress(item) ||
        _implementerId(item) != key.$3 ||
        (hinted && !_isLiveProgress(item))) {
      return _ProgressStart.drop;
    }
    final flight = _ProgressFlight(
      version: item.version,
      generation: _generationOf(owner, _FactoryRead.items),
      hinted: hinted,
    );
    _progressRetryTimers.remove(key)?.cancel();
    _progressRetryArmed.remove(key);
    _progressBusy.add(key);
    _progressFlights[key] = flight;
    // The one-per-second gate belongs to hinted rechecks. The background
    // scan is already rate-limited by its own stale interval; charging it to
    // the hint window would swallow the first hint after a discovery read.
    if (hinted) _progressStarted[key] = _now();
    active[owner] = (active[owner] ?? 0) + 1;
    _progressDirty.remove(key);
    _progressQueued.remove(key);
    _progressHinted.remove(key);
    unawaited(_readHintedProgress(key));
    return _ProgressStart.started;
  }

  /// Arms one retry for a dirty key held by the one-per-second limit. The
  /// scheduler owns at most one timer per key, and dropping the key cancels it.
  void _armProgressRetry(_ProgressKey key) {
    if (_progressRetryTimers.containsKey(key) ||
        _progressRetryArmed.contains(key)) {
      return;
    }
    final started = _progressStarted[key];
    if (started == null) return;
    final remaining = _progressInterval - _now().difference(started);
    if (remaining <= Duration.zero) return;
    _progressRetryArmed.add(key);
    _progressRetryTimers[key] = Timer(remaining, () {
      _progressRetryTimers.remove(key);
      if (_disposed || !_isCurrentOwner(key.$1)) return;
      _drainProgress();
    });
  }

  /// One worker hint: activity, telemetry or todos from the implementer's
  /// session. The first hint opens a fixed window; hints inside it only leave
  /// the key dirty, so a burst never opens more than one read per window.
  void _hintProgress(Host owner, String itemId, String agentId) {
    if (_disposed || !_isCurrentOwner(owner)) return;
    final key = (owner, itemId, agentId);
    final item = byId(owner.name, itemId);
    if (item == null ||
        !_isLiveProgress(item) ||
        _implementerId(item) != agentId) {
      return;
    }
    _queueProgress(owner, item, hinted: true, priority: true);
    if (_progressTimers.containsKey(key)) return;
    _progressTimers[key] = Timer(_progressWindow, () {
      _progressTimers.remove(key);
      _drainProgressHints(owner);
    });
  }

  /// Applies the scheduler from a hint window. The window's host is a scope
  /// check, not a second queue: hints and background reads share one drain.
  void _drainProgressHints(Host owner) {
    if (_disposed || !_isCurrentOwner(owner)) return;
    _drainProgress();
  }

  /// Reads one keyed progress answer. Only the bridge's reply changes the
  /// count: a frame never supplies a completed task. Owner identity, worker
  /// ID, item version, list generation and eligibility are all checked again
  /// here, so a delayed reply cannot land on the worker that replaced its
  /// requester.
  Future<void> _readHintedProgress(_ProgressKey key) async {
    final owner = key.$1;
    final itemId = key.$2;
    final flight = _progressFlights[key];
    if (flight == null) return;
    FactoryWorkerProgress? read;
    try {
      read = await owner.client.factoryWorkerProgress(itemId);
    } catch (_) {
      read = null;
    }
    final current = _progressFlights.remove(key);
    _progressBusy.remove(key);
    _progressRetryTimers.remove(key)?.cancel();
    _progressRetryArmed.remove(key);
    if (!identical(current, flight) ||
        _disposed ||
        !_isCurrentOwner(owner) ||
        !_isCurrent(owner, _FactoryRead.items, flight.generation)) {
      _drainProgress();
      return;
    }
    final item = byId(owner.name, itemId);
    if (item == null ||
        !_wantsProgress(item) ||
        item.version != flight.version ||
        _implementerId(item) != key.$3 ||
        (flight.hinted && !_isLiveProgress(item))) {
      _drainProgress();
      return;
    }
    final cacheKey = _key(owner.name, itemId);
    final held = _progress[cacheKey];
    final changed =
        held?.agentId != key.$3 ||
        held?.read?.known != read?.known ||
        !listEquals(held?.read?.tasksDone, read?.tasksDone);
    // A quiet worker still moves the reading time: freshness is about when
    // the bridge last answered, not about whether the count changed.
    _progress[cacheKey] = (
      agentId: key.$3,
      version: item.version,
      at: _now(),
      read: read,
    );
    if (changed && !_disposed) notifyListeners();
    _drainProgress();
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
    final generation = _nextCommandGeneration(owner);
    final request = FactoryCommand.fromJson({
      ...command.toJson(),
      'requestId': _requestID(),
      'expectedVersion': current?.version ?? command.expectedVersion,
    });
    _conflicts.remove(_key(host, id));
    try {
      final item = await owner.client.factoryCommand(id, request);
      // A newer command or a new host with this name owns the list now. This
      // answer belongs to the command that issued it and must not overwrite
      // what that command's successor put there.
      if (!_isCurrentWrite(owner, generation)) return item;
      // What the command answered is compared with what was on screen: a
      // command the bridge took but that left the decision as it was says so
      // on its card (factory-legibility D5).
      final outcome = current == null ? null : commandOutcomeOf(current, item);
      if (!_apply(host, item, owner: owner, generation: generation)) {
        return item;
      }
      if (outcome == null) {
        _outcomes.remove(_key(host, id));
      } else {
        _outcomes[_key(host, id)] = (version: item.version, text: outcome);
      }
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
        if (_isCurrentWrite(owner, generation)) _apply(host, item);
      } catch (_) {
        item = null;
      }
      if (!_isCurrentWrite(owner, generation)) {
        if (failure.status != 409) rethrow;
        if (rethrowConflict) throw BridgeFailure(failure.status, conflictWords);
        return item ??
            current ??
            (throw BridgeFailure(failure.status, describeFailure(failure)));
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
    // The transport reads the flag out of the body, so a 409 whose body was
    // JSON is answered here. A body that was not JSON has no flag to read, and
    // the decode is kept for a bridge that predates the typed member.
    if (failure.stale) return true;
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
    // The transport parses a refusal's reason and field out of the body
    // (factory-authoring 2 D2), so a factory conflict answers from the typed
    // member and needs no second decode here.
    final typed = failure.reason;
    if (typed != null && typed.trim().isNotEmpty) {
      return _sentence(typed.trim());
    }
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
    final generation = _nextCommandGeneration(owner);
    final item = await owner.client.createFactoryItem(draft);
    if (_apply(host, item, owner: owner, generation: generation)) {
      notifyListeners();
    }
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
    final generation = _nextCommandGeneration(owner);
    final item = await owner.client.handOffPlan(agentID, snapshotID, draft);
    if (_apply(host, item, owner: owner, generation: generation)) {
      notifyListeners();
    }
    return item;
  }

  // The commands a screen sends (F6 decision 5). Each names what the person
  // decided, never a wire payload: `ui/` reads `model/` and never touches
  // `client/` (F1's boundary), and a command is built here where the wire is.

  /// Approves a draft and starts it.
  Future<FactoryItem> approve(
    String host,
    String id, {
    bool rethrowConflict = false,
  }) => command(
    host,
    id,
    _command({'kind': 'approve'}),
    rethrowConflict: rethrowConflict,
  );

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
  /// it, more rounds allowed, optionally more merges allowed at the merge cap
  /// (design D3, D7), and optionally another `{model, thinking}` for the
  /// implementer alone.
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
    int merges = 0,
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
        if (merges > 0) 'additionalMerges': merges,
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

  /// Changes the models of one item. A role left out keeps its own. An empty
  /// [roles] names nothing that moved and sends nothing.
  ///
  /// A refusal — a moved version's conflict included — is thrown, as it is for
  /// the other single-item commands: the sheet that asked says why in its own
  /// words beside the fields, rather than reporting a change that never
  /// happened.
  Future<FactoryItem> repointItem(
    String host,
    String id, {
    required Map<RouteRole, RouteSpec> roles,
  }) {
    final moved = <String, Object>{
      for (final entry in roles.entries)
        if (!entry.value.isEmpty)
          switch (entry.key) {
            RouteRole.implementer => 'implementerRouting',
            RouteRole.reviewer => 'reviewerRouting',
            RouteRole.followUpReviewer => 'followUpReviewerRouting',
          }: entry.value
              .toJson(),
    };
    if (moved.isEmpty) {
      return Future.error(
        ArgumentError.value(roles, 'roles', 'names no role that moved'),
      );
    }
    return command(
      host,
      id,
      _command({'kind': 'set_route', ...moved}),
      rethrowConflict: true,
    );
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

  /// Stops the runtime of the item's worker and records it as stopped, which
  /// answers the recovery decision the item is stopped on
  /// (`web/bridge/factory_stop_worker.go`).
  ///
  /// It is the way out of an attestation the bridge refuses because a runtime
  /// is still live: the factory ends the process itself, keeps the agent record
  /// and the retained checkout, and then records the attestation. The bridge
  /// refuses a worker that is in the middle of a turn, and says so; that reason
  /// is thrown rather than recorded as [conflictWords], because the card shows
  /// the bridge's own words and offers the action again.
  Future<FactoryItem> stopWorker(String host, String id, String decisionId) =>
      command(
        host,
        id,
        _command({
          'kind': 'stop_worker',
          'decisionId': decisionId,
          'reason': 'Stopped from the recovery card',
        }),
        rethrowConflict: true,
      );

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
    String reason = '',
    bool autoAssess = true,
    List<FactoryAcceptanceCriterion>? acceptanceCriteria,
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
        if (reason.trim().isNotEmpty) 'reason': reason,
        'autoAssess': autoAssess,
        if (acceptanceCriteria != null)
          'acceptanceCriteria': [
            for (final criterion in acceptanceCriteria) criterion.toJson(),
          ],
      },
    }),
  );

  /// The host-advertised verification profiles for [projectRoot] on [host], as
  /// the defaults view serves them. A host that cannot be read, or one that
  /// serves no catalog, answers an empty list rather than blocking the sheet.
  Future<List<FactoryVerificationProfileView>> verificationProfiles(
    String host,
    String projectRoot,
  ) async {
    final owner = _ownerOf(host);
    if (owner == null) return const [];
    try {
      final view = await owner.client.factoryDefaults(projectRoot);
      return view.verificationProfiles ?? const [];
    } catch (_) {
      return const [];
    }
  }

  /// Adds [check] to the checks [projectRoot] does not wait for. It changes
  /// nothing when the check is already there. A settings document somebody else
  /// changed meanwhile is read again and tried once more; any other failure is
  /// thrown.
  Future<void> doNotWaitFor(
    String host,
    String projectRoot,
    FactoryCheckKey check,
  ) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    for (var attempt = 0; attempt < 2; attempt++) {
      final current = await owner.client.projectSettings(projectRoot);
      final settings = current.settings;
      final existing =
          settings.factoryDefaults?.checksNotWaited ??
          const <FactoryCheckKey>[];
      if (existing.any(
        (each) =>
            each.kind == check.kind &&
            each.name == check.name &&
            each.appID == check.appID,
      )) {
        return;
      }
      final json = settings.toJson();
      final factory = <String, dynamic>{
        ...?(json['factoryDefaults'] as Map<String, dynamic>?),
      };
      factory['checksNotWaited'] = [
        for (final each in existing) each.toJson(),
        check.toJson(),
      ];
      json['factoryDefaults'] = factory;
      final next = ProjectSettings.fromJson(json);
      try {
        await owner.client.putProjectSettings(
          projectRoot,
          next,
          etag: current.etag,
        );
        if (!_disposed) notifyListeners();
        if (_started) unawaited(refresh(host));
        return;
      } on BridgeFailure catch (failure) {
        if (failure.status != 412 || attempt > 0) rethrow;
      }
    }
  }

  /// Says the work counts as done.
  Future<FactoryItem> complete(String host, String id) =>
      command(host, id, _command({'kind': 'complete'}));

  /// Authorizes the plan change [proposal] names, with the routing and the
  /// strategy the person chose (plan change review plan, task 3).
  ///
  /// Every field names the exact thing being authorized: the proposal and the
  /// version it was read at, the approved revision and hash it was written
  /// against, and the hash binding its candidate bytes. A command from a card
  /// whose proposal has moved is refused, and the refusal says so.
  ///
  /// The refusal is thrown rather than kept as a conflict line: the card
  /// shows the bridge's own words and offers what clears it, and a person
  /// deciding on a stale proposal needs to see why (a conflict's general
  /// words would hide the revision that moved).
  Future<FactoryItem> authorizeRevision(
    String host,
    String id, {
    required String proposalId,
    required int proposalVersion,
    required int baseRevision,
    required String baseHash,
    required String candidateHash,
    required String routing,
    required String strategy,
  }) => command(
    host,
    id,
    _command({
      'kind': 'revision_authorize',
      'revision': {
        'proposalId': proposalId,
        'proposalVersion': proposalVersion,
        'baseRevision': baseRevision,
        'baseHash': baseHash,
        'candidateHash': candidateHash,
        'routing': routing,
        'strategy': strategy,
      },
    }),
    rethrowConflict: true,
  );

  /// Rejects the plan change [proposal] names: the question is closed and the
  /// work keeps the revision it was started under (plan change review plan,
  /// task 3).
  Future<FactoryItem> rejectRevision(
    String host,
    String id, {
    required String proposalId,
    required int proposalVersion,
    String reason = '',
  }) => command(
    host,
    id,
    _command({
      'kind': 'revision_reject',
      'reason': reason,
      'revision': {
        'proposalId': proposalId,
        'proposalVersion': proposalVersion,
      },
    }),
    rethrowConflict: true,
  );

  /// Withdraws the plan change [proposal] names, which frees the item for a
  /// replacement rather than closing the question (plan change review plan,
  /// task 3).
  Future<FactoryItem> withdrawRevision(
    String host,
    String id, {
    required String proposalId,
    required int proposalVersion,
    String reason = '',
  }) => command(
    host,
    id,
    _command({
      'kind': 'revision_supersede',
      'reason': reason,
      'revision': {
        'proposalId': proposalId,
        'proposalVersion': proposalVersion,
      },
    }),
    rethrowConflict: true,
  );

  /// Reopens a completed item. The records that called it done stay.
  Future<FactoryItem> reopen(String host, String id) =>
      command(host, id, _command({'kind': 'reopen'}));

  /// Moves the item to [target] between rounds (multi-host factory design
  /// H5, decision 5): admitted only when the item's latest round is
  /// published and no worker is running. The next spawn on the new host starts
  /// fresh from the published head, and the old host is asked to release its
  /// checkouts.
  Future<FactoryItem> move(String host, String id, String target) => command(
    host,
    id,
    _command({
      'kind': 'move',
      'move': {'host': target},
    }),
  );

  /// Stops the work, keeping what it produced. It is destructive and the
  /// screen confirms it first. It is not [stop], which stops the poller.
  ///
  /// A stop is a pause: the item stays `stopped` and can be resumed with
  /// [resumeItem] (factory pause and close D4).
  Future<FactoryItem> stopItem(String host, String id, {String reason = ''}) =>
      command(host, id, _command({'kind': 'stop', 'reason': reason}));

  /// Continues a paused item (factory pause and close D1): the bridge refuses
  /// it unless the item is `stopped`. The reason travels with the `resumed`
  /// event, and the item returns to the state its newest effect implies.
  Future<FactoryItem> resumeItem(
    String host,
    String id, {
    String reason = '',
  }) => command(host, id, _command({'kind': 'resume', 'reason': reason}));

  /// Ends the work, whether or not it landed (factory pause and close D3). It
  /// is the one manual end, and a reason is required. With [closePR], the
  /// factory comments the reason on the open pull request and closes it too;
  /// without it the pull request is left open.
  Future<FactoryItem> closeItem(
    String host,
    String id, {
    required String reason,
    bool closePR = false,
  }) => command(
    host,
    id,
    _command({
      'kind': 'close',
      'reason': reason,
      'close': {'closePR': closePR},
    }),
  );

  /// Discards a draft: it leaves every list, the queue and the Floor, and it
  /// can never be approved (factory-authoring 1 D1). It is not [stopItem],
  /// which stops work that has run; a draft never did, and a discard records
  /// its own terminal state.
  ///
  /// Destructive and not undoable, so the screen confirms it first. [reason] is
  /// optional and travels with the `discarded` history event.
  Future<FactoryItem> discard(
    String host,
    String id, {
    String reason = '',
    bool rethrowConflict = false,
  }) => command(
    host,
    id,
    _command({'kind': 'discard', 'reason': reason}),
    rethrowConflict: rethrowConflict,
  );

  /// Discards several drafts in one all-or-nothing request (factory-authoring 1
  /// D3), which is how a draft that others need is thrown away together with
  /// them: one item left pointing at a discarded draft would fail the moment it
  /// was approved.
  ///
  /// Every item is checked before the first is journalled, so a refusal leaves
  /// the journal exactly as it was, and the reason names the item that blocked
  /// it. The answer carries the items in the state the discard left them.
  Future<List<FactoryItem>> discardMany(
    String host,
    List<String> ids, {
    String reason = '',
  }) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final generation = _nextCommandGeneration(owner);
    final request = FactoryDiscardRequest(
      requestID: _requestID(),
      reason: reason.trim().isEmpty ? null : reason.trim(),
      items: [
        for (final id in ids)
          FactoryDiscardItem(
            id: id,
            // The version the store read it at is what keeps the discard safe
            // against a draft approved between the read and the request.
            expectedVersion: byId(host, id)?.version ?? 0,
          ),
      ],
    );
    final items = await owner.client.factoryDiscard(request);
    if (_isCurrentWrite(owner, generation)) {
      for (final item in items) {
        _apply(host, item, owner: owner, generation: generation);
      }
      notifyListeners();
    }
    return items;
  }

  /// Sets [id]'s priority with the `set_priority` command (factory queue
  /// priority D5).
  ///
  /// The command names the version on screen, so the bridge refuses a change
  /// decided against an item that moved. A refusal — a terminal state, a stale
  /// version, or a tier below the item's inherited floor — is worded by
  /// [command] on the way up, and the item is read again so the screen shows
  /// where it stands.
  Future<FactoryItem> setPriority(
    String host,
    String id,
    FactoryPriority priority, {
    String reason = '',
  }) => command(
    host,
    id,
    _command({
      'kind': 'set_priority',
      'reason': reason,
      'queue': {'priority': priority.wire},
    }),
  );

  /// Sets whether the review is skipped when the plan was followed and the
  /// checks pass, with the `set_review` command. Only a person may choose it;
  /// a refusal is thrown so the switch can say it and go back.
  Future<FactoryItem> setReview(
    String host,
    String id, {
    required bool skipIfClean,
  }) => command(
    host,
    id,
    _command({
      'kind': 'set_review',
      'review': {'skipIfClean': skipIfClean},
    }),
    rethrowConflict: true,
  );

  /// Sets who builds and who reviews a draft, with the `set_crew` command.
  /// Only a person may choose it; a refusal is thrown so the picker can say it.
  Future<FactoryItem> setCrew(
    String host,
    String id,
    FactoryCrewCommand crew,
  ) => command(
    host,
    id,
    _command({'kind': 'set_crew', 'crew': crew.toJson()}),
    rethrowConflict: true,
  );

  /// Sets several items' priorities in one all-or-nothing request (D5): how a
  /// submission or a selection is moved to a tier together, keeping the items
  /// in their current queue order.
  ///
  /// Every item's version as the store read it travels with the request, so a
  /// stale item refuses the whole batch. The answer carries the items as the
  /// move left them, and they replace the store's copies.
  Future<List<FactoryItem>> setPriorityBatch(
    String host,
    List<String> ids,
    FactoryPriority priority, {
    String reason = '',
  }) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final generation = _nextCommandGeneration(owner);
    final trimmed = reason.trim();
    final request = FactorySetPriorityRequest(
      requestID: _requestID(),
      priority: priority.wire,
      reason: trimmed.isEmpty ? null : trimmed,
      items: [
        for (final id in ids)
          FactorySetPriorityItem(
            id: id,
            expectedVersion: byId(host, id)?.version ?? 0,
          ),
      ],
    );
    final result = await owner.client.factorySetPriority(request);
    if (_isCurrentWrite(owner, generation)) {
      for (final item in result.items) {
        _apply(host, item, owner: owner, generation: generation);
      }
      notifyListeners();
    }
    return result.items;
  }

  /// Re-reads the files a draft records, at the refs it recorded, and replaces
  /// its text where one moved (factory-authoring 4 D2).
  ///
  /// A draft keeps the text it read, so the file moving on its branch changes
  /// nothing until someone asks for the new text. It answers the fields that
  /// moved, each with the commit it recorded and the commit it reads now; an
  /// empty list means every file still held what the draft recorded, and the
  /// bridge then wrote nothing at all.
  Future<List<WorkItemSourceRefresh>> refreshSources(
    String host,
    String id,
  ) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final held = byId(host, id);
    if (held == null) throw StateError('no work item named $id');
    final generation = _nextCommandGeneration(owner);
    final answer = await owner.client.factoryRefreshSources(
      id,
      FactorySourcesRefreshRequest(
        requestID: _requestID(),
        // The version the store read it at, so a draft approved between the read
        // and the request is refused rather than rewritten.
        expectedVersion: held.version,
      ),
    );
    if (_apply(host, answer.item, owner: owner, generation: generation)) {
      notifyListeners();
    }
    return [
      for (final moved in answer.refreshed)
        WorkItemSourceRefresh(
          field: moved.field,
          oldCommit: moved.oldCommit,
          newCommit: moved.newCommit,
        ),
    ];
  }

  /// The live items on [host] that name one of [ids] in their needs or
  /// not-alongside edges, and are not themselves in [ids]: the drafts a discard
  /// of that set would be refused for (factory-authoring 1 D2).
  ///
  /// A discarded item's own edges are history and block nothing, which is the
  /// rule the bridge applies, so a dependent already discarded is not listed.
  /// Read from what this store already holds, so naming them costs no request.
  List<FactoryItem> liveDependentsOf(String host, Set<String> ids) {
    final out = <FactoryItem>[];
    for (final item in _items[host] ?? const <FactoryItem>[]) {
      if (ids.contains(item.id) || item.state == 'discarded') continue;
      final edges = <String>[...?item.needs, ...?item.notAlongside];
      if (edges.any(ids.contains)) out.add(item);
    }
    return List.unmodifiable(out);
  }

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

  /// Starts a blocked queued item on its blocking need's current published
  /// pull request head without dropping the need edge (blast radius design
  /// D3). The bridge refuses it unless the item is queued and its blocking
  /// need has a published pull request head, and it keeps the ready gate on the
  /// need edge, so the item still cannot go ready before the need is met.
  Future<FactoryItem> softStart(String host, String id) =>
      command(host, id, _command({'kind': 'soft_start'}));

  /// Merges the reviewed pull request and completes the item.
  ///
  /// The reviewed identity is the item's own record of the pull request the
  /// person was shown — the forge's id for it (the node id is what GitHub also
  /// gives), the reviewed head and the base it lands on — never a value the
  /// surface assembled (F6 decision 5). The bridge refuses a pull request with
  /// no identity (400) and a merge that leaves the item's active run undecided
  /// (409), so both are resolved here: [mergeTargetOf] finds the identity, and
  /// [runActiveOfItem] says whether one of [mergeRunStop] or
  /// [mergeRunContinue] has to be named with it.
  ///
  /// [runChoice] is the person's own answer, asked by the item page while the
  /// run is active: a merge finishes a reviewed item, so a run that keeps going
  /// is chosen rather than assumed (factory reliability, finding 3). A merge
  /// that names no choice while the run is active is not sent at all: it is a
  /// command the bridge answers 409.
  Future<FactoryItem> mergeAndComplete(
    String host,
    String id, {
    String strategy = 'squash',
    String runChoice = '',
  }) {
    final item = byId(host, id);
    final target = item == null ? null : mergeTargetOf(item);
    if (target == null) throw StateError(noMergeTargetNote);
    final active = runActiveOfItem(item!);
    if (active && runChoice.isEmpty) throw StateError(noMergeRunChoiceNote);
    final key = (host, id);
    // Said at once, before the bridge answers: nobody can press twice.
    _pressed.add(key);
    notifyListeners();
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
              if (target.forgeID.isNotEmpty) 'forgeId': target.forgeID,
              'headSha': target.headSHA,
              'baseRef': target.baseRef,
            },
          ],
          'strategy': strategy,
          'completeAfter': true,
          // Only a run that is still working has a choice to record: nothing
          // is asked, and nothing is cancelled, for an item between turns.
          if (active) 'runChoice': runChoice,
        },
      }),
    ).whenComplete(() {
      _pressed.remove(key);
      notifyListeners();
    });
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

  /// Takes a hold on [host]'s item: [reason] is required, [until] is when the
  /// holder is asked about it, and [stopStep] ends a running step now rather
  /// than waiting for it (factory hold D2, D3).
  Future<FactoryItem> hold(
    String host,
    String id, {
    required String reason,
    DateTime? until,
    bool stopStep = false,
  }) => _holdCommand(host, id, {
    'kind': 'hold',
    'reason': reason,
    if (until != null || stopStep)
      'hold': {
        if (until != null) 'until': until.toUtc().toIso8601String(),
        if (stopStep) 'stopStep': true,
      },
  });

  /// Moves the end time of the hold [holdID].
  Future<FactoryItem> extendHold(
    String host,
    String id, {
    required String holdID,
    required DateTime until,
  }) => _holdCommand(host, id, {
    'kind': 'extend_hold',
    'hold': {'holdId': holdID, 'until': until.toUtc().toIso8601String()},
  });

  /// Ends the hold [holdID] as [mode] says (D10).
  Future<FactoryItem> releaseHold(
    String host,
    String id, {
    required String holdID,
    required FactoryReleaseMode mode,
  }) => _holdCommand(host, id, {
    'kind': 'release_hold',
    'hold': {'holdId': holdID, 'mode': mode.wire},
  });

  /// Passes the hold [holdID] to this caller, with their reason (D12).
  Future<FactoryItem> takeOver(
    String host,
    String id, {
    required String holdID,
    required String reason,
  }) => _holdCommand(host, id, {
    'kind': 'take_over',
    'reason': reason,
    'hold': {'holdId': holdID},
  });

  /// A hold command: a refusal is thrown to the sheet that sent it, which keeps
  /// what the person typed, and the item's status is read again either way,
  /// because what the caller may do moved with the hold.
  Future<FactoryItem> _holdCommand(
    String host,
    String id,
    Map<String, Object?> fields,
  ) async {
    final owner = _ownerOf(host);
    try {
      return await command(host, id, _command(fields), rethrowConflict: true);
    } finally {
      if (owner != null && !_disposed) unawaited(_readItemStatus(owner, id));
    }
  }

  /// Who [host]'s bridge says is asking, once [readCaller] has answered.
  Actor? callerOf(String host) => _callers[host];

  /// Whether that answer is in, or could not be read.
  CallerState callerStateOf(String host) => _callers.containsKey(host)
      ? CallerState.known
      : _callerFailed.contains(host)
      ? CallerState.failed
      : CallerState.loading;

  /// Asks [host] who is asking (`GET /api/identity`), once: a hold's owner is
  /// told from anyone else by it. A failed read is remembered and asked again
  /// by the next call.
  Future<void> readCaller(String host) async {
    final owner = _ownerOf(host);
    if (owner == null ||
        _callers.containsKey(host) ||
        !_callerReads.add(host)) {
      return;
    }
    try {
      final identity = await owner.client.identity();
      if (_disposed || !_isLiveHost(owner)) return;
      _callers[host] = identity.actor;
      _callerFailed.remove(host);
    } on Object {
      if (_disposed) return;
      _callerFailed.add(host);
    } finally {
      _callerReads.remove(host);
    }
    notifyListeners();
  }

  /// What a version conflict says (F6 plan 1): not an error the person made.
  static const conflictWords = 'This changed while you were deciding';

  /// Reads one item by its id, for the screen a link opened: the list route is
  /// small, and the drill-in needs the whole item.
  ///
  /// A discarded item is held apart rather than in the list, so the list reads
  /// that follow never draw it in a queue or on the Floor while its own page
  /// still answers (factory-authoring 1 D4).
  Future<FactoryItem> read(String host, String id) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final generation = _nextCommandGeneration(owner);
    final item = await owner.client.factoryItem(id);
    if (item.state == 'discarded') {
      (_detached[host] ??= <String, FactoryItem>{})[id] = item;
      notifyListeners();
      return item;
    }
    if (_apply(host, item, owner: owner, generation: generation)) {
      notifyListeners();
    }
    return item;
  }

  /// Puts [item] in [host]'s list, replacing the copy it supersedes or adding
  /// it when the list has not seen it. A write that carries its owner and
  /// generation is kept only while that host and command are still current;
  /// an older item version never replaces a newer one either.
  bool _apply(String host, FactoryItem item, {Host? owner, int? generation}) {
    if (owner != null &&
        generation != null &&
        !_isCurrentWrite(owner, generation)) {
      return false;
    }
    final holdingOwner = owner ?? _ownerOf(host);
    final held = _items[host] ?? const <FactoryItem>[];
    final at = held.indexWhere((each) => each.id == item.id);
    final previous = at >= 0 ? held[at] : null;
    if (at >= 0 && held[at].version > item.version) return false;
    if (holdingOwner != null &&
        item.version < _knownVersion(holdingOwner, item.id)) {
      return false;
    }
    // A discarded item is in no list at all (factory-authoring 1 D4): it is
    // held apart, so `items` never draws it in a queue or on the Floor, while
    // `byId` still answers it and its own page stays reachable by its link.
    final detached = _detached[host];
    if (item.state == 'discarded') {
      final known = detached?[item.id];
      if (known != null && known.version > item.version) return false;
      if (detached != null) {
        detached[item.id] = item;
      } else {
        _detached[host] = {item.id: item};
      }
      if (at >= 0) {
        final rest = [...held]..removeAt(at);
        _items[host] = List.unmodifiable(rest);
      }
      _rememberVersion(owner ?? _ownerOf(host), item.id, item.version);
      _loaded.add(host);
      _lastRead[host] = _now();
      _failure.remove(host);
      _invalidateFlights(owner ?? _ownerOf(host));
      return true;
    }
    // An item that is live again leaves the held-apart set: the list is where
    // it belongs, and two copies would be two answers for one id.
    detached?.remove(item.id);
    final next = at < 0
        ? [...held, item]
        : [for (var i = 0; i < held.length; i++) i == at ? item : held[i]];
    _items[host] = List.unmodifiable(next);
    // What a command or an open screen read is the whole record.
    _full.add(_key(host, item.id));
    _rememberVersion(owner ?? _ownerOf(host), item.id, item.version);
    _loaded.add(host);
    _lastRead[host] = _now();
    _failure.remove(host);
    // The item just applied is newer than any read already in flight for this
    // host, so those snapshots must not write over it when they answer.
    _invalidateFlights(owner ?? _ownerOf(host));
    if (holdingOwner != null) {
      _noteProgressItem(holdingOwner, previous, item);
    }
    return true;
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
    unawaited(
      _wait(delay).then((_) {
        if (_disposed || epoch != _pollEpoch) return;
        if (_nextPollAt != next) return;
        _nextPollAt = null;
        unawaited(refresh());
      }),
    );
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

  /// The client that reaches [host], when the Studio knows it: a model that
  /// reads a route no other screen names takes it from here (pictures P5).
  BridgeClient? clientFor(String host) => _ownerOf(host)?.client;

  /// Remembers the newest version this host lifetime has reported for [id].
  /// A snapshot and a stream frame both move it; a replayed older frame does
  /// not ask for another read.
  void _rememberVersion(Host? owner, String id, int version) {
    if (owner == null) return;
    final key = (owner, id);
    final held = _versions[key] ?? 0;
    if (version > held) _versions[key] = version;
  }

  int _knownVersion(Host owner, String id) {
    final held = _versions[(owner, id)] ?? 0;
    final item = byId(owner.name, id);
    return item != null && item.version > held ? item.version : held;
  }

  /// Follows one host's fleet stream. The other stores read the same stream;
  /// a factory frame belongs to the host whose bridge sent it, never to every
  /// host with an item of the same id.
  void _follow(Host owner) {
    if (_streams.containsKey(owner)) return;
    final stream = owner.fleet;
    final wiring = _FactoryStreamWiring(
      events: stream.events.listen((event) {
        _applyStreamEvent(owner, event);
      }),
      gaps: stream.gaps.listen((_) {
        _requestReconcile(owner);
      }),
      state: stream.state,
    );
    wiring.listen = () => _streamStateChanged(owner, stream.state.value);
    _streams[owner] = wiring;
    wiring.state.addListener(wiring.listen!);
  }

  /// A stream that reaches live again after it was live once may have missed
  /// frames while it was gone, so its list is reconciled. The first handshake
  /// is left to discovery's read: otherwise a live stream adds a second list
  /// read to the one a newly found host just started.
  void _streamStateChanged(Host owner, StreamState now) {
    final wiring = _streams[owner];
    if (_disposed || wiring == null || !_isLiveHost(owner)) return;
    final before = wiring.streamState;
    wiring.streamState = now;
    if (now != StreamState.live || before == StreamState.live) return;
    if (!wiring.liveSeen) {
      wiring.liveSeen = true;
      return;
    }
    _requestReconcile(owner);
  }

  /// Applies one frame from a host's shared stream.
  ///
  /// A `factory_item` frame names a changed item: an ordinary change reads
  /// that one item, while an unknown id, a resync, a gap or a replay hole asks
  /// for one host snapshot. Activity, telemetry and todos from an
  /// implementer's session are hints to recheck that implementer's committed
  /// tasks; every other kind belongs to another store.
  void _applyStreamEvent(Host owner, StreamEvent event) {
    if (_disposed || !_isLiveHost(owner)) return;
    final Object? decoded;
    try {
      decoded = jsonDecode(event.data);
    } catch (_) {
      return;
    }
    if (decoded is! Map<String, dynamic>) return;
    final kind = decoded['kind'];
    if (kind == DeltaKind.deltaActivity.wire ||
        kind == DeltaKind.deltaTelemetry.wire ||
        kind == DeltaKind.deltaTodos.wire) {
      _applyWorkerHint(owner, decoded);
      return;
    }
    if (kind != DeltaKind.deltaFactoryItem.wire) return;
    _applyFactoryItemDelta(owner, decoded);
  }

  /// Reads an implementer's activity frame as a hint for its own item only.
  /// The classifier here is the fleet store's: a delta's session ID is the
  /// agent row's ID, which for a factory worker is its agent ID. A session
  /// from another agent, a reviewer, or a frame that does not parse is not a
  /// hint and changes nothing.
  void _applyWorkerHint(Host owner, Map<String, dynamic> decoded) {
    final FleetDelta delta;
    try {
      delta = FleetDelta.fromJson(decoded);
    } catch (_) {
      return;
    }
    final session = delta.sessionID;
    if (session.isEmpty) return;
    for (final item in List.of(_items[owner.name] ?? const <FactoryItem>[])) {
      if (!_wantsProgress(item)) continue;
      if (item.state != 'implementing' && item.state != 'repairing') continue;
      for (final worker in item.workers) {
        if (worker.role == 'implementer' && worker.agentID == session) {
          _hintProgress(owner, item.id, worker.agentID);
          break;
        }
      }
    }
  }

  /// Applies one `factory_item` frame: an ordinary change to a known item
  /// reads that one item, and a membership question asks for a host snapshot.
  /// A replayed or older version is already held and asks for nothing.
  void _applyFactoryItemDelta(Host owner, Map<String, dynamic> decoded) {
    final FactoryItemDelta delta;
    try {
      delta = FactoryItemDelta.fromJson(decoded);
    } catch (_) {
      return;
    }
    if (delta.resync == true) {
      _requestReconcile(owner);
      return;
    }
    final id = delta.itemID;
    final version = delta.version;
    if (id == null || id.isEmpty || version == null || version < 1) return;
    if (version <= _knownVersion(owner, id)) return;
    // An item this host does not hold is a membership change: the snapshot
    // tells us whether it is new or was discarded, and adds it with the
    // bridge's own version. Details are only for rows we already hold.
    if (byId(owner.name, id) == null) {
      _requestReconcile(owner);
      return;
    }
    _rememberVersion(owner, id, version);
    // An item a screen holds open refreshes its whole record. Any other is read
    // as its summary, in the one list read that covers every item that moved,
    // so a busy factory does not cost a whole record per change.
    if (_open.containsKey(_key(owner.name, id))) {
      _wantDetail(owner, id, version);
    } else {
      _scheduleReconcile(owner);
    }
  }

  /// Queues one item read. The newest version wins when several frames land
  /// before a read can start; duplicate and older frames never add work.
  void _wantDetail(Host owner, String id, int version) {
    if (_disposed || !_isLiveHost(owner)) return;
    final key = (owner, id);
    final held = _wanted[key] ?? 0;
    if (version > held) _wanted[key] = version;
    // Count the reads already running too: a burst of distinct ids arrives
    // one frame at a time and drains as it arrives, so waiting ids alone
    // would never reveal how large the burst was.
    final queued = {
      for (final key in _wanted.keys)
        if (identical(key.$1, owner)) key.$2,
      for (final key in _fetching)
        if (identical(key.$1, owner)) key.$2,
    }.length;
    if (queued > _itemBurstLimit) {
      // A burst this large is membership churn, not a handful of transitions.
      // One snapshot is authoritative for every id in it; the generation bump
      // discards any detail that started before the snapshot.
      _dropWanted(owner);
      _bumpMembership(owner);
      _requestReconcile(owner);
      return;
    }
    _drainItemReads(owner);
  }

  /// Starts queued detail reads while this host has a free place. At most
  /// [_itemFlightBatch] reads run at once; the rest stay in [_wanted] and are
  /// started as earlier ones finish.
  void _drainItemReads(Host owner) {
    if (_disposed || !_isLiveHost(owner)) return;
    var active = _fetching.where((key) => identical(key.$1, owner)).length;
    for (final entry in _wanted.entries.toList()) {
      if (active >= _itemFlightBatch) return;
      if (!identical(entry.key.$1, owner)) continue;
      if (!_fetching.add(entry.key)) continue;
      active++;
      _wanted.remove(entry.key);
      unawaited(
        _readDetail(
          owner,
          entry.key.$2,
          entry.value,
          _membershipGeneration(owner),
        ),
      );
    }
  }

  /// Reads one changed item. A result is kept only while this host lifetime
  /// and its membership generation are still current, and only at or above
  /// the version the frame asked for and the newest version already held.
  Future<void> _readDetail(
    Host owner,
    String id,
    int requested,
    int generation,
  ) async {
    final key = (owner, id);
    final name = owner.name;
    FactoryItem? item;
    try {
      item = await owner.client.factoryItem(id);
    } catch (_) {
      item = null;
    }
    _fetching.remove(key);
    if (_disposed) return;
    if (!_isCurrentOwner(owner) || generation != _membershipGeneration(owner)) {
      // A snapshot started after this read may already have applied the
      // version it asked for. That is the coalesced reconciliation; asking
      // again for the same version would make one burst into two list reads.
      final current = byId(name, id);
      if (current == null || current.version < requested) {
        _requestReconcile(owner);
      }
      return;
    }
    final queued = _wanted[key];
    if (item == null) {
      // A missing detail is a membership question, not a reason to retry the
      // same item in a tight loop. Clear the pending reads and let one host
      // snapshot, or the recovery poll, say what the bridge still holds.
      _requestReconcile(owner);
      return;
    }
    final row = byId(name, id);
    if (row == null ||
        item.version < requested ||
        item.version < _knownVersion(owner, id)) {
      if (row != null && queued != null && queued > requested) {
        // A newer frame landed while this detail was in flight; its read is
        // still queued and wins over the result that just arrived.
        _drainItemReads(owner);
        return;
      }
      _wanted.remove(key);
      _requestReconcile(owner);
      return;
    }
    // A newer frame landed while this read was running. Its request is still
    // queued under this key; the result just returned is not the newest truth.
    if (queued != null && queued > item.version) {
      _drainItemReads(owner);
      return;
    }
    _wanted.remove(key);
    // A row kept for its merge that turns out to have ended without one goes,
    // as the list says.
    final ended =
        _mergeProbed.containsKey(_key(name, id)) &&
        !_open.containsKey(_key(name, id)) &&
        (item.state == 'closed' || item.state == 'discarded') &&
        !itemIsMerged(item);
    if (ended) _unmerged.remove((name, id));
    final next = <FactoryItem>[
      for (final each in _items[name] ?? const <FactoryItem>[])
        if (each.id != id) each else if (!ended) item,
    ];
    _items[name] = List.unmodifiable(next);
    _full.add(_key(name, id));
    _noteProgressItem(owner, row, item);
    _rememberVersion(owner, id, item.version);
    final outcome = _outcomes[_key(name, id)];
    if (outcome != null && item.version > outcome.version) {
      _outcomes.remove(_key(name, id));
    }
    _loaded.add(name);
    _lastRead[name] = _now();
    _failure.remove(name);
    // A list read that started before this detail may answer with the older
    // row. [_readItems] keeps a newer held row, so the detail is not lost, and
    // no second list read is asked for here.
    if (_started && isActiveItem(item)) _schedule(activePoll);
    // The item moved, so its status line is read again — that item's alone,
    // which is what moves its row between the Floor's sections in seconds
    // (fast statuses spec D2).
    unawaited(_readItemStatus(owner, id));
    _drainItemReads(owner);
    notifyListeners();
  }

  /// Forgets queued detail work for [owner] after a snapshot or an error.
  void _dropWanted(Host owner) {
    _wanted.removeWhere((key, _) => identical(key.$1, owner));
  }

  /// Asks for one host snapshot for every membership question: an unknown
  /// item, a discarded record, a lagging response, an overflow or a gap. One
  /// coalesced reconciliation covers all frames that land in the same burst.
  void _requestReconcile(Host owner) {
    _dropWanted(owner);
    _scheduleReconcile(owner);
  }

  /// Coalesces every trigger from one host into a single host refresh. A
  /// timer rather than a microtask lets a burst of frames and a replay gap
  /// land before the read is asked for, and it can be cancelled when the host
  /// goes away. While one reconciliation is pending or running, later
  /// triggers are already covered by its snapshot.
  void _scheduleReconcile(Host owner) {
    if (_disposed || !_isLiveHost(owner)) return;
    final wiring = _streams[owner];
    if (wiring == null || wiring.reconcile != null || wiring.reconciling) {
      return;
    }
    wiring.reconciling = true;
    wiring.reconcile = Timer(Duration.zero, () {
      wiring.reconcile = null;
      if (_disposed || !_isLiveHost(owner)) return;
      if (!identical(_streams[owner], wiring)) return;
      unawaited(
        refresh(owner.name).whenComplete(() {
          if (identical(_streams[owner], wiring)) wiring.reconciling = false;
        }),
      );
    });
  }

  /// Releases a forgotten host's flights and stream. The reads themselves
  /// cannot be cancelled, but their generations are gone, so their answers
  /// cannot reach a host later discovered under the same name.
  void _dropHostState(Host owner) {
    final routes = _flights.remove(owner);
    if (routes != null) {
      for (final flight in routes.values) {
        flight.again = false;
        final done = flight.done;
        flight.done = null;
        if (done != null && !done.isCompleted) done.complete();
      }
    }
    _streams.remove(owner)?.dispose();
    _versions.removeWhere((key, _) => identical(key.$1, owner));
    _listEtags.remove(owner);
    _wanted.removeWhere((key, _) => identical(key.$1, owner));
    _fetching.removeWhere((key) => identical(key.$1, owner));
    _generations.remove(owner);
    _commandGenerations.remove(owner);
    _timelineShown.remove(owner);
    _openTimelineSince.removeWhere((key, _) => identical(key.$1, owner));
    // A host that is added again is read afresh, so nothing is remembered
    // about whether the bridge it had served the one-item status route, nor
    // which of its items were read on their own.
    _itemStatusMissing.remove(owner);
    _itemStatusReads.removeWhere((key, _) => identical(key.$1, owner));
    _itemStatusDeltas.remove(owner);
    // The requests themselves finish; their Host fence keeps the answers out.
    _timelineReads.remove(owner);
    _progressPending.remove(owner);
    _dropProgressHints(owner);
    _usage.removeWhere((key, _) => key.startsWith('${owner.name}|'));
    _usageFailures.removeWhere((key, _) => key.startsWith('${owner.name}|'));
    _usageUnavailable.removeWhere((key) => key.startsWith('${owner.name}|'));
    _usageReadAt.removeWhere((key, _) => key.startsWith('${owner.name}|'));
    _usageReading.removeWhere((key) => key.startsWith('${owner.name}|'));
  }

  /// Cancels a host's pending hint windows and forgets its hint state. Reads
  /// already in flight cannot be cancelled, but their answers are discarded
  /// by the host and generation checks in [_readHintedProgress].
  void _dropProgressHints(Host owner) {
    for (final entry in _progressTimers.entries.toList()) {
      if (identical(entry.key.$1, owner)) {
        entry.value.cancel();
        _progressTimers.remove(entry.key);
      }
    }
    for (final entry in _progressRetryTimers.entries.toList()) {
      if (identical(entry.key.$1, owner)) {
        entry.value.cancel();
        _progressRetryTimers.remove(entry.key);
      }
    }
    final keys = <_ProgressKey>{
      for (final key in _progressRetryArmed)
        if (identical(key.$1, owner)) key,
      for (final key in _progressBusy)
        if (identical(key.$1, owner)) key,
      for (final key in _progressDirty)
        if (identical(key.$1, owner)) key,
      for (final key in _progressQueued)
        if (identical(key.$1, owner)) key,
      for (final key in _progressStarted.keys)
        if (identical(key.$1, owner)) key,
      for (final key in _progressFlights.keys)
        if (identical(key.$1, owner)) key,
      for (final key in _progressHinted)
        if (identical(key.$1, owner)) key,
    };
    for (final key in keys) {
      _progressRetryArmed.remove(key);
      _progressBusy.remove(key);
      _progressDirty.remove(key);
      _progressQueued.remove(key);
      _progressStarted.remove(key);
      _progressFlights.remove(key);
      _progressHinted.remove(key);
    }
    _progressPending.remove(owner);
    _progress.removeWhere((key, _) => key.startsWith('${owner.name}|'));
  }

  /// The registry changed: every host it lists has an item list, and a host it
  /// has forgotten takes its list with it (spec D9).
  void _hostsChanged() {
    if (_disposed) return;
    final listed = {for (final owner in _hosts.hosts) owner.name};
    // A flight is scoped to the Host object that opened it. When a host is
    // forgotten, its in-flight reads may still finish, but they must not write
    // into a host discovered later under the same name.
    final live = _hosts.hosts.toSet();
    final stale = <Host>{
      for (final owner in _flights.keys)
        if (!live.contains(owner)) owner,
      for (final owner in _generations.keys)
        if (!live.contains(owner)) owner,
      for (final owner in _commandGenerations.keys)
        if (!live.contains(owner)) owner,
      for (final owner in _progressPending)
        if (!live.contains(owner)) owner,
      for (final key in _progressTimers.keys)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _progressRetryTimers.keys)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _progressRetryArmed)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _progressBusy)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _progressDirty)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _progressQueued)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _progressStarted.keys)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _progressFlights.keys)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _progressHinted)
        if (!live.contains(key.$1)) key.$1,
      for (final owner in _streams.keys)
        if (!live.contains(owner)) owner,
      for (final key in _versions.keys)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _wanted.keys)
        if (!live.contains(key.$1)) key.$1,
      for (final key in _fetching)
        if (!live.contains(key.$1)) key.$1,
    };
    for (final owner in stale) {
      _dropHostState(owner);
    }
    var dropped = false;
    for (final name in _items.keys.toList(growable: false)) {
      if (listed.contains(name)) continue;
      _items.remove(name);
      _unreadable.remove(name);
      _closedWorkers.remove(name);
      _full.removeWhere((key) => key.startsWith('$name|'));
      _open.removeWhere((key, _) => key.startsWith('$name|'));
      _openProbed.removeWhere((key) => key.startsWith('$name|'));
      _opening.removeWhere((key) => key.startsWith('$name|'));
      _detailFailure.removeWhere((key, _) => key.startsWith('$name|'));
      // What described that list describes nothing now: a host that is added
      // again is read afresh rather than opening on the list this one left.
      // Dropping the generation also discards a read still in flight.
      _loaded.remove(name);
      _lastRead.remove(name);
      _failure.remove(name);
      _conflicts.removeWhere((key, _) => key.startsWith('$name|'));
      _callers.remove(name);
      _callerFailed.remove(name);
      // A line a command left describes one host's item, so a host that is
      // added again must not open on it.
      _outcomes.removeWhere((key, _) => key.startsWith('$name|'));
      // A status describes one item of one host, so a host that is added again
      // must not open on what the host it replaced derived: an id that repeats
      // — the same repository, the same worker — would otherwise draw another
      // host's cause and unpushed work until the next statuses read.
      _statuses.remove(name);
      // Timelines and their failures are host-scoped for the same reason.
      _timelines.removeWhere((key, _) => key.startsWith('$name|'));
      _timelineFailures.removeWhere((key, _) => key.startsWith('$name|'));
      // Usage and its failures belong to the host that answered too.
      _usage.removeWhere((key, _) => key.startsWith('$name|'));
      _usageFailures.removeWhere((key, _) => key.startsWith('$name|'));
      _usageUnavailable.removeWhere((key) => key.startsWith('$name|'));
      _usageReadAt.removeWhere((key, _) => key.startsWith('$name|'));
      _usageReading.removeWhere((key) => key.startsWith('$name|'));
      // Health is per host too, and about that host's daemon: a host added
      // again must not open on the troubles the host it replaced reported.
      _health.remove(name);
      // The host settings and the capacity reports are the hosts' own answers:
      // a host added again must not open on what the host it replaced said of
      // its lanes and its room (multi-host factory design H5, H6).
      _hostSettings.remove(name);
      _hostCapacities.remove(name);
      dropped = true;
    }
    var added = false;
    for (final owner in _hosts.hosts) {
      if (_items.containsKey(owner.name)) continue;
      _items[owner.name] = const [];
      _unreadable[owner.name] = const [];
      added = true;
    }
    for (final owner in _hosts.hosts) {
      _follow(owner);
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
    for (final timer in _settleTimers.values) {
      timer.cancel();
    }
    unawaited(_mergeAnnouncements.close());
    stop();
    // A refresh waiting on a route that never answers must not hold its caller
    // after the store is gone. The reads themselves finish on their own; their
    // answers are already discarded by [_isCurrent].
    for (final routes in _flights.values) {
      for (final flight in routes.values) {
        flight.again = false;
        final done = flight.done;
        flight.done = null;
        if (done != null && !done.isCompleted) done.complete();
      }
    }
    _flights.clear();
    _generations.clear();
    _commandGenerations.clear();
    _timelineShown.clear();
    _openTimelineSince.clear();
    _timelineReads.clear();
    _wanted.clear();
    _fetching.clear();
    _dropAllProgressWork(dropCache: true);
    for (final wiring in _streams.values) {
      wiring.dispose();
    }
    _streams.clear();
    _versions.clear();
    _hosts.removeListener(_hostsChanged);
    super.dispose();
  }
}

/// The one factory reader on a host's shared fleet stream.
class _FactoryStreamWiring {
  _FactoryStreamWiring({
    required this.events,
    required this.gaps,
    required this.state,
  }) : streamState = state.value,
       liveSeen = state.value == StreamState.live;

  final StreamSubscription<StreamEvent> events;
  final StreamSubscription<void> gaps;
  final ValueListenable<StreamState> state;

  /// The store's listener on [state], kept so it can be taken off again.
  VoidCallback? listen;

  /// The stream's state as of the last notification.
  StreamState streamState;

  /// Whether this stream has already reached live. The first handshake is
  /// covered by the discovery read; only a later return is a reconciliation.
  bool liveSeen;

  /// One pending coalesced host refresh, and whether that refresh is running.
  /// Later triggers while either is true are already covered by its snapshot.
  Timer? reconcile;
  bool reconciling = false;

  void dispose() {
    reconcile?.cancel();
    events.cancel();
    gaps.cancel();
    final listen = this.listen;
    if (listen != null) state.removeListener(listen);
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
  'draft' || 'needs_input' || 'stopped' || 'closed' || 'discarded' => false,
  _ => true,
};

/// The one line a hold gives the Floor: the bridge's own words when it sent
/// them, or a plain word when an older bridge sent a hold without detail.
String _holdWords(FactoryHold? hold) {
  final words = hold?.detail?.trim() ?? '';
  return words.isEmpty ? 'Paused' : words;
}

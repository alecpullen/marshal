// The routes are named for what they do and their fields stay private, so the
// parameters cannot be initializing formals: Dart has no private named
// parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/host.dart' show HostReach;
import '../client/transport.dart';
import 'age.dart';
import 'factory_store.dart';
import 'fleet_store.dart' show FleetStore, describeFailure;
import 'inbox_model.dart' show Ask, InboxModel;
import 'marshal_model.dart' show MarshalTask;
import 'place.dart';
import 'reference_links.dart';
import 'thread_ref.dart' show ThreadStatus;
import 'work_item_model.dart' show statusOfItem;

/// What opens the first line of a prompt the bridge sent Marshal
/// (`contract.MarshalUpdatePrefix`): `[marshal-update <id>]`.
///
/// The prefix alone proves nothing, because a person can type it. A turn is an
/// update only when the watch also lists the id.
const marshalUpdatePrefix = '[marshal-update ';

/// What a daemon that cannot run Marshal gets, whether it has never heard of
/// the route (404) or answers that it is not available (501).
const marshalUnsupportedWords =
    "This daemon can't run Marshal yet. Update it, then try again.";

/// The states Marshal's page is designed for (marshal-always-on D23).
enum MarshalPageState {
  /// Nothing has answered yet, or the agent is starting.
  loading,

  /// Marshal is running and nothing has been said.
  firstUse,
  watching,

  /// A turn is running.
  working,
  paused,

  /// There is no agent behind the conversation.
  notRunning,
  unreachable,

  /// The last read was refused; what it answered before is still shown.
  stale,
  unauthorized,
}

/// The five routes the page reads and presses.
@immutable
class MarshalWatchRoutes {
  const MarshalWatchRoutes({
    required this.home,
    required this.watch,
    required this.answer,
    required this.setPaused,
    required this.drop,
  });

  factory MarshalWatchRoutes.forClient(BridgeClient client) =>
      MarshalWatchRoutes(
        home: client.marshalHome,
        watch: client.marshalWatch,
        answer: (decision, option) => client.answerMarshalDecision(
          decision,
          MarshalAnswerRequest(optionID: option),
        ),
        setPaused: (paused) =>
            client.setMarshalWatching(MarshalWatchingRequest(paused: paused)),
        drop: client.dropMarshalCommitment,
      );

  final Future<MarshalHome> Function() home;
  final Future<MarshalWatch> Function() watch;
  final Future<void> Function(String decisionId, String optionId) answer;
  final Future<void> Function(bool paused) setPaused;
  final Future<void> Function(String commitmentId) drop;
}

/// One way to answer a decision, as a button draws it.
@immutable
class MarshalOptionView {
  const MarshalOptionView({
    required this.id,
    required this.label,
    this.recommended = false,
    this.opensItem,
  });

  final String id;
  final String label;
  final bool recommended;

  /// The item this option opens. Opening is not an answer: the decision stays
  /// open, so "Read the change" never uses up the question it is about.
  final String? opensItem;
}

/// One question Marshal asked, as its card and its panel row draw it.
@immutable
class MarshalDecisionView {
  const MarshalDecisionView({
    required this.id,
    required this.question,
    required this.why,
    required this.options,
    required this.createdAt,
    this.open = true,
    this.settled = '',
    this.settledAt,
    this.itemIds = const {},
    this.sending,
    this.refusal,
    this.blocked,
  });

  final String id;
  final String question;
  final String why;

  /// The recommended option first.
  final List<MarshalOptionView> options;
  final DateTime createdAt;
  final bool open;

  /// The one line a settled decision collapses to.
  final String settled;
  final DateTime? settledAt;

  /// The work items it is about.
  final Set<String> itemIds;

  /// The option pressed and not yet settled, or null.
  final String? sending;

  /// Why the last press was refused, in the bridge's words.
  final String? refusal;

  /// Why no option may be pressed now, or null when one may.
  final String? blocked;

  bool get canAnswer => open && sending == null && blocked == null;

  MarshalOptionView? get recommended {
    for (final option in options) {
      if (option.recommended) return option;
    }
    return null;
  }
}

/// How one watched thing stands, for its row's mark.
enum MarshalWatchTone { needsYou, moving, waiting }

/// Something Marshal watches: a commitment, or the factory itself.
@immutable
class MarshalCommitmentView {
  const MarshalCommitmentView({
    required this.id,
    required this.title,
    required this.sentence,
    this.goal = '',
    this.next = '',
    this.itemIds = const [],
    this.since,
    this.tone = MarshalWatchTone.waiting,
    this.dropping = false,
    this.failure,
  });

  /// Empty for the factory's own row, which cannot be dropped.
  final String id;
  final String title;

  /// One sentence saying what it waits on.
  final String sentence;
  final String goal;
  final String next;
  final List<String> itemIds;
  final DateTime? since;
  final MarshalWatchTone tone;

  /// Whether *Stop watching* is in flight.
  final bool dropping;

  /// Why the last *Stop watching* was refused.
  final String? failure;

  bool get isFactory => id.isEmpty;
}

/// Something Marshal did without being asked, as the bridge recorded it.
@immutable
class MarshalActionView {
  const MarshalActionView({
    required this.id,
    required this.title,
    required this.reason,
    required this.at,
    this.itemId = '',
  });

  final String id;

  /// What it did, in words: "Checked Journal patches again".
  final String title;
  final String reason;
  final DateTime at;
  final String itemId;
}

/// One turn the bridge started because something changed.
@immutable
class MarshalUpdateView {
  const MarshalUpdateView({required this.id, required this.at});

  final String id;
  final DateTime at;
}

/// The factory's numbers on one host.
typedef MarshalCounts = ({int items, int running, int stopped, int queued});

/// What Marshal is watching, asking and has done on one host, and whether
/// there is an agent behind its conversation (marshal-always-on §4.5).
///
/// It reads when it is asked to, when the host's stream says the watch changed,
/// and when the host comes back. The one timer it holds runs while the daemon
/// says the agent is starting or failed, because nothing on the stream says
/// when that ends. A daemon that cannot run Marshal is not asked again until
/// the person, a delta or a reconnect asks.
class MarshalWatchModel extends ChangeNotifier {
  MarshalWatchModel({
    required this.host,
    MarshalWatchRoutes? routes,
    FleetStore? fleet,
    FactoryStore? factory,
    InboxModel? inbox,
    String? Function(String key)? read,
    void Function(String key, String value)? save,
    DateTime Function()? now,
  }) : _routes = routes,
       _fleet = fleet,
       _factory = factory,
       _inbox = inbox,
       _save = save,
       _now = now ?? DateTime.now {
    _seenAt = DateTime.tryParse(read?.call(seenKey(host)) ?? '');
    _fleetVersion = fleet?.marshalWatchVersion(host) ?? 0;
    _wasLive = fleet?.reach(host) == HostReach.live;
    _wasDown = fleet?.reach(host) == HostReach.unreachable;
    fleet?.addListener(_fleetMoved);
    factory?.addListener(_storesMoved);
    inbox?.addListener(_storesMoved);
  }

  /// A model holding what a fixture hands it. Its routes, when it has some, are
  /// never read by themselves.
  factory MarshalWatchModel.seeded({
    required String host,
    required DateTime Function() now,
    MarshalHome? home,
    MarshalWatch? watch,
    Object? homeFailure,
    Object? watchFailure,
    MarshalWatchRoutes? routes,
    DateTime? readAt,
    DateTime? seenAt,
    bool turnRunning = false,
    bool conversationEmpty = false,
    int othersInNow = 0,
    MarshalCounts? counts,
    Map<String, String> names = const {},
    Map<int, String> pulls = const {},
    Set<String> moving = const {},
    Map<String, String> sending = const {},
    Map<String, String> refusals = const {},
  }) => MarshalWatchModel(host: host, routes: routes, now: now)
    .._home = home
    .._watch = watch
    .._homeFailure = homeFailure
    .._watchFailure = watchFailure
    .._readAt = readAt ?? (watch == null ? null : now())
    .._seenAt = seenAt
    .._turnRunning = turnRunning
    .._conversationEmpty = conversationEmpty
    .._sending.addAll(sending)
    .._refusals.addAll(refusals)
    .._seeded = (
      others: othersInNow,
      counts: counts,
      names: names,
      pulls: pulls,
      moving: moving,
    );

  final String host;
  final MarshalWatchRoutes? _routes;
  final FleetStore? _fleet;
  final FactoryStore? _factory;
  final InboxModel? _inbox;
  final void Function(String key, String value)? _save;
  final DateTime Function() _now;

  /// What a fixture says the stores hold.
  ({
    int others,
    MarshalCounts? counts,
    Map<String, String> names,
    Map<int, String> pulls,
    Set<String> moving,
  })?
  _seeded;

  MarshalHome? _home;
  MarshalWatch? _watch;
  Object? _homeFailure;
  Object? _watchFailure;
  DateTime? _readAt;
  DateTime? _seenAt;
  bool _turnRunning = false;
  bool _conversationEmpty = false;

  final _sending = <String, String>{};
  final _refusals = <String, String>{};
  final _dropping = <String>{};
  final _dropFailures = <String, String>{};
  bool _pausing = false;
  String? _pauseFailure;

  int _fleetVersion = 0;
  bool _wasLive = false;
  bool _wasDown = false;
  Timer? _again;
  Future<void>? _inflight;
  bool _readAgain = false;
  bool _disposed = false;

  /// How soon a daemon that says the agent is starting is asked again.
  static const startingPoll = Duration(seconds: 5);

  /// How soon one that says it failed is. The bridge backs off by itself, so
  /// asking sooner learns nothing.
  static const failedPoll = Duration(seconds: 30);

  /// How many of what it did on its own are listed before *All actions*.
  static const recentActions = 5;

  /// The preference a host's last seen update is kept under.
  static String seenKey(String host) => 'marshal.seen.$host';

  // ── What answered ──────────────────────────────────────────────────────

  /// The one conversation, or null before the daemon named it.
  MarshalTask? get task {
    final home = _home;
    return home == null ? null : MarshalTask.of(home.task, host: host);
  }

  /// Whether this daemon cannot run Marshal at all.
  bool get unsupported =>
      _home == null &&
      (_missing(_homeFailure) || (_routes == null && _homeFailure == null));

  /// Whether the daemon runs Marshal and cannot watch yet: the two arrive in
  /// separate releases, and a conversation is worth having without the watch.
  bool get watchUnsupported => _watch == null && _missing(_watchFailure);

  static bool _missing(Object? failure) =>
      failure is BridgeFailure &&
      (failure.status == 404 || failure.status == 501);

  static bool _refused(Object? failure) =>
      failure is BridgeFailure &&
      (failure.status == 401 || failure.status == 403);

  /// Whether [failure] is a host that did not answer, rather than one that
  /// answered no. A relay answers for a host it cannot reach.
  static bool _silent(Object? failure) => switch (failure) {
    null => false,
    BridgeFailure(:final status) =>
      status == 502 || status == 503 || status == 504,
    _ => true,
  };

  bool get _signedOut =>
      _fleet?.reach(host) == HostReach.unauthorized ||
      _refused(_homeFailure) ||
      _refused(_watchFailure);

  bool get _hostDown =>
      _fleet?.reach(host) == HostReach.unreachable ||
      _silent(_homeFailure) ||
      _silent(_watchFailure);

  bool get _behind =>
      _homeFailure != null || (_watchFailure != null && !watchUnsupported);

  /// Whether a turn is running, as the conversation last reported it: a host
  /// that drops mid-turn keeps this true, so the screen can say it is
  /// reconnecting instead of losing what it was saying.
  bool get turnRunning => _turnRunning;

  /// Whether the host is not answering now.
  bool get hostDown => _hostDown;

  MarshalPageState get state {
    if (_signedOut) return MarshalPageState.unauthorized;
    if (_hostDown) return MarshalPageState.unreachable;
    if (unsupported) return MarshalPageState.notRunning;
    final home = _home;
    if (home == null) {
      return _homeFailure == null
          ? MarshalPageState.loading
          : MarshalPageState.notRunning;
    }
    if (home.agent == CoordinatorAgentState.coordinatorAgentFailed) {
      return MarshalPageState.notRunning;
    }
    if (home.agent == CoordinatorAgentState.coordinatorAgentStarting) {
      return MarshalPageState.loading;
    }
    if (_watch == null && _watchFailure == null) {
      return MarshalPageState.loading;
    }
    if (_behind) return MarshalPageState.stale;
    if (_turnRunning) return MarshalPageState.working;
    if (paused) return MarshalPageState.paused;
    if (isFirstUse) return MarshalPageState.firstUse;
    return MarshalPageState.watching;
  }

  /// Why Marshal is not running, in plain words, or null when it is.
  String? get notRunningBecause {
    if (state != MarshalPageState.notRunning) return null;
    if (unsupported) return marshalUnsupportedWords;
    final failure = _homeFailure;
    if (_home == null && failure != null) return describeFailure(failure);
    final detail = (_home?.detail ?? '').trim();
    return detail.isEmpty ? 'Its agent stopped.' : detail;
  }

  /// Whether nothing has been said and nothing is being followed.
  bool get isFirstUse {
    final watch = _watch;
    return _conversationEmpty &&
        (watch == null ||
            (watch.watching.updates.isEmpty &&
                watch.decisions.isEmpty &&
                watch.commitments.isEmpty));
  }

  /// D17's words: the one line that says how Marshal is.
  String get statusSentence {
    final now = _now();
    final readAt = _readAt;
    return switch (state) {
      MarshalPageState.unauthorized => 'Signed out',
      MarshalPageState.unreachable =>
        readAt == null
            ? 'Host unreachable'
            : 'Host unreachable · last read ${ago(readAt, now)}',
      MarshalPageState.notRunning => 'Not running',
      MarshalPageState.loading => _home == null ? 'Connecting' : 'Starting',
      MarshalPageState.stale =>
        readAt == null
            ? 'Could not be read again'
            : 'Last read ${ago(readAt, now)}',
      MarshalPageState.working =>
        paused ? 'Working · watching paused' : 'Working · $_checked',
      MarshalPageState.paused => _pausedWords,
      MarshalPageState.firstUse || MarshalPageState.watching => _watchingWords,
    };
  }

  String get _pausedWords {
    final held = _watch?.watching.held ?? 0;
    if (held == 0) return 'Watching paused';
    return 'Watching paused · $held ${held == 1 ? 'change' : 'changes'} held';
  }

  String get _watchingWords {
    if (watchUnsupported) return "Ready · this daemon can't watch yet";
    final items = counts?.items;
    if (items == null) return 'Watching · $_checked';
    return 'Watching $items ${items == 1 ? 'item' : 'items'} · $_checked';
  }

  String get _checked {
    final at = lastCheckAt;
    return at == null ? 'not checked yet' : 'checked ${ago(at, _now())}';
  }

  /// "just now", or "2m ago".
  static String ago(DateTime at, DateTime now) {
    final age = relativeAge(at, now);
    return age == 'now' ? 'just now' : '$age ago';
  }

  /// When the factory was last checked, or null before the first check: Go
  /// writes a time that was never set as the year 1.
  DateTime? get lastCheckAt {
    final at = DateTime.tryParse(_watch?.watching.lastCheckAt ?? '');
    return at == null || at.year < 2000 ? null : at;
  }

  /// When the watch last answered.
  DateTime? get readAt => _readAt;

  bool get paused => _watch?.watching.paused ?? false;

  /// Whether pausing is offered: the watch answered, and nothing is in flight.
  bool get canPause => _watch != null && !_pausing && blocked == null;

  /// Why the last pause or resume was refused.
  String? get pauseFailure => _pauseFailure;

  /// Why nothing may act now, or null when it may. What could not be read again
  /// may describe facts that have changed, so it offers no action.
  String? get blocked {
    if (_signedOut) return 'Sign in again to answer';
    if (_hostDown) return 'This can be answered once $host is reachable again';
    if (_behind) return 'This could not be read again, so it may have changed';
    return null;
  }

  // ── The three sections ─────────────────────────────────────────────────

  /// The host's items, or null while its factory has not been read.
  MarshalCounts? get counts {
    final seeded = _seeded;
    if (seeded != null) return seeded.counts;
    final factory = _factory;
    if (factory == null || !factory.loaded(host)) return null;
    var items = 0;
    var running = 0;
    var stopped = 0;
    var queued = 0;
    for (final item in factory.items(host: host)) {
      if (item.state == 'closed' || item.state == 'discarded') continue;
      items++;
      if (item.state == 'queued') queued++;
      if (item.state == 'stopped') {
        stopped++;
      } else if (statusOfItem(item) == ThreadStatus.running) {
        running++;
      }
    }
    return (items: items, running: running, stopped: stopped, queued: queued);
  }

  /// Every decision the watch holds, oldest first.
  List<MarshalDecisionView> get decisions => [
    for (final decision in _watch?.decisions ?? const <MarshalDecision>[])
      _decisionView(decision),
  ]..sort((a, b) => a.createdAt.compareTo(b.createdAt));

  /// The ones waiting, oldest first.
  List<MarshalDecisionView> get openDecisions => [
    for (final decision in decisions)
      if (decision.open) decision,
  ];

  MarshalDecisionView? decision(String id) {
    for (final each in decisions) {
      if (each.id == id) return each;
    }
    return null;
  }

  MarshalDecisionView _decisionView(MarshalDecision d) {
    final open = d.status == MarshalDecisionStatus.marshalDecisionOpen;
    final options = [
      for (final option in d.options)
        MarshalOptionView(
          id: option.id,
          label: option.label,
          recommended: option.id == d.recommended,
          opensItem: (option.openItem ?? '').isEmpty ? null : option.openItem,
        ),
    ];
    return MarshalDecisionView(
      id: d.id,
      question: d.question,
      why: d.why,
      options: [
        for (final option in options)
          if (option.recommended) option,
        for (final option in options)
          if (!option.recommended) option,
      ],
      createdAt: _time(d.createdAt),
      open: open,
      settled: open ? '' : _settledWords(d),
      settledAt: DateTime.tryParse(d.settledAt ?? ''),
      itemIds: {
        for (final basis in d.basis) basis.itemID,
        for (final option in d.options) ?option.command?.itemID,
      },
      sending: _sending[d.id],
      refusal: _refusals[d.id],
      blocked: blocked,
    );
  }

  static String _settledWords(MarshalDecision d) {
    if (d.status == MarshalDecisionStatus.marshalDecisionSuperseded) {
      final why = (d.detail ?? '').trim();
      if (why.isEmpty) return 'Superseded';
      return why.toLowerCase().startsWith('superseded')
          ? why
          : 'Superseded: $why';
    }
    if (d.status == MarshalDecisionStatus.marshalDecisionAnswered) {
      for (final option in d.options) {
        if (option.id != d.answer) continue;
        final done = option.command == null ? null : _past(option.label);
        return done ?? 'You chose “${option.label}”';
      }
      return 'Answered';
    }
    // A status a newer daemon sent: it is not open, so it offers nothing.
    return 'No longer waiting';
  }

  /// "Merge #689" as something that was done, or null for a verb this build
  /// does not know: a wrong tense reads worse than a quotation.
  static String? _past(String label) {
    const verbs = {
      'merge': 'Merged',
      'approve': 'Approved',
      'retry': 'Retried',
      'stop': 'Stopped',
      'check': 'Checked',
      'close': 'Closed',
    };
    final cut = label.indexOf(' ');
    if (cut < 0) return null;
    final past = verbs[label.substring(0, cut).toLowerCase()];
    return past == null ? null : '$past${label.substring(cut)}';
  }

  /// The factory first, then the open commitments, oldest first.
  List<MarshalCommitmentView> get commitments {
    final asked = {for (final decision in openDecisions) ...decision.itemIds};
    final open = [
      for (final c in _watch?.commitments ?? const <MarshalCommitment>[])
        if (c.status == MarshalCommitmentStatus.marshalCommitmentWatching) c,
    ]..sort((a, b) => _time(a.createdAt).compareTo(_time(b.createdAt)));
    return [
      ?_factoryRow,
      for (final c in open)
        MarshalCommitmentView(
          id: c.id,
          title: c.title,
          sentence: _firstOf([c.waitingOn, c.next, c.goal]),
          goal: c.goal.trim(),
          next: (c.next ?? '').trim(),
          itemIds: c.itemIDs ?? const [],
          since: _time(c.createdAt),
          tone: (c.itemIDs ?? const []).any(asked.contains)
              ? MarshalWatchTone.needsYou
              : (c.itemIDs ?? const []).any(_moving)
              ? MarshalWatchTone.moving
              : MarshalWatchTone.waiting,
          dropping: _dropping.contains(c.id),
          failure: _dropFailures[c.id],
        ),
    ];
  }

  MarshalCommitmentView? get _factoryRow {
    final now = counts;
    if (now == null) return null;
    return MarshalCommitmentView(
      id: '',
      title: 'Factory',
      sentence: [
        '${now.items} ${now.items == 1 ? 'item' : 'items'}',
        '${now.running} running',
        if (now.stopped > 0) '${now.stopped} stopped',
      ].join(', '),
      since: lastCheckAt,
      tone: now.running > 0
          ? MarshalWatchTone.moving
          : MarshalWatchTone.waiting,
    );
  }

  bool _moving(String itemId) {
    final seeded = _seeded;
    if (seeded != null) return seeded.moving.contains(itemId);
    final item = _factory?.byId(host, itemId);
    return item != null && statusOfItem(item) == ThreadStatus.running;
  }

  /// Newest first.
  List<MarshalActionView> get actions => [
    for (final action in _watch?.actions ?? const <MarshalAction>[])
      MarshalActionView(
        id: action.id,
        title: _did(action),
        reason: action.reason.trim(),
        at: _time(action.at),
        itemId: action.itemID,
      ),
  ]..sort((a, b) => b.at.compareTo(a.at));

  static String _did(MarshalAction action) {
    final title = action.title.trim().isEmpty
        ? action.itemID
        : action.title.trim();
    return switch (action.kind) {
      'reconcile' => 'Checked $title again',
      'retry' => 'Retried $title',
      'create_draft' => 'Drafted $title',
      _ => title,
    };
  }

  /// The asks Now holds on this host that are not already a decision here.
  int get othersInNow {
    final seeded = _seeded;
    if (seeded != null) return seeded.others;
    final here = {for (final decision in openDecisions) ...decision.itemIds};
    // A stopped item is listed under Now's *Stopped*, so it is not counted as
    // needing the person there, or here.
    bool stopped(String? id) =>
        id != null &&
        (_factory?.statusOf(host, id)?.cause ?? '').trim().isNotEmpty;
    return (_inbox?.asks ?? const <Ask>[])
        .where(
          (ask) =>
              ask.host == host &&
              !here.contains(ask.thread?.id) &&
              !stopped(ask.thread?.id),
        )
        .length;
  }

  // ── The conversation ───────────────────────────────────────────────────

  /// What the conversation's session reports: whether a turn is running, and
  /// whether it holds no turn at all.
  void conversation({required bool running, required bool empty}) {
    if (_turnRunning == running && _conversationEmpty == empty) return;
    _turnRunning = running;
    _conversationEmpty = empty;
    if (!_disposed) notifyListeners();
  }

  /// "Quiet since 14:14 · 5 checks", or null when there was no quiet stretch.
  String? get quietLine {
    final watching = _watch?.watching;
    final since = DateTime.tryParse(watching?.quietSince ?? '');
    final checks = watching?.quietChecks ?? 0;
    if (since == null || checks < 1) return null;
    return 'Quiet since ${clock(since, _now())} · '
        '$checks ${checks == 1 ? 'check' : 'checks'}';
  }

  /// The update [messageText] opened, or null when it is a person's message:
  /// one with no prefix, or one whose id the watch does not list.
  MarshalUpdateView? updateFor(String messageText) {
    if (!messageText.startsWith(marshalUpdatePrefix)) return null;
    final end = messageText.indexOf(']');
    if (end < 0) return null;
    final id = messageText.substring(marshalUpdatePrefix.length, end).trim();
    for (final update in _watch?.watching.updates ?? const <MarshalUpdate>[]) {
      if (update.id != id) continue;
      return MarshalUpdateView(id: id, at: _time(update.at));
    }
    return null;
  }

  /// When the first update since the last visit was, or null when there is
  /// none, or when this device has never been here: a first visit has no
  /// "last".
  DateTime? get firstUnseen {
    final seen = _seenAt;
    if (seen == null) return null;
    DateTime? first;
    for (final update in _watch?.watching.updates ?? const <MarshalUpdate>[]) {
      final at = _time(update.at);
      if (!at.isAfter(seen)) continue;
      if (first == null || at.isBefore(first)) first = at;
    }
    return first;
  }

  /// When the newest update was, or null when there is none.
  DateTime? get newestUpdateAt {
    DateTime? newest;
    for (final update in _watch?.watching.updates ?? const <MarshalUpdate>[]) {
      final at = _time(update.at);
      if (newest == null || at.isAfter(newest)) newest = at;
    }
    return newest;
  }

  /// The updates the watch holds, newest first, with what Marshal wrote about
  /// each: empty while its turn runs, when it failed, or for an older daemon.
  List<({String id, DateTime at, String text})> get updateLines {
    final updates = _watch?.watching.updates ?? const <MarshalUpdate>[];
    final order = {for (final (i, update) in updates.indexed) update.id: i};
    final lines = [
      for (final update in updates)
        (id: update.id, at: _time(update.at), text: (update.text ?? '').trim()),
    ];
    lines.sort((a, b) {
      final byTime = b.at.compareTo(a.at);
      if (byTime != 0) return byTime;
      // Keep the daemon's own order when two updates share an instant.
      return (order[a.id] ?? 0).compareTo(order[b.id] ?? 0);
    });
    return lines;
  }

  /// Marshal's answer to the person's newest message, or null before the first.
  MarshalReply? get reply => _watch?.watching.reply;

  /// Remembers that everything up to [at] was shown. [firstUnseen] stays where
  /// it is until the next visit: moving the rule while it is being read would
  /// lose it.
  void markSeen(DateTime at) =>
      _save?.call(seenKey(host), at.toUtc().toIso8601String());

  /// A clock time, with its day once it is not today's.
  static String clock(DateTime at, DateTime now) {
    final local = at.toLocal();
    final today = now.toLocal();
    String two(int n) => n.toString().padLeft(2, '0');
    final time = '${two(local.hour)}:${two(local.minute)}';
    if (local.year == today.year &&
        local.month == today.month &&
        local.day == today.day) {
      return time;
    }
    const months = [
      'Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', //
      'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec',
    ];
    return '${local.day} ${months[local.month - 1]} $time';
  }

  /// What an item is called: its title, or its id when no store holds it.
  String nameOf(String itemId) {
    final seeded = _seeded?.names[itemId];
    if (seeded != null) return seeded;
    final title = _factory?.byId(host, itemId)?.title.trim() ?? '';
    return title.isEmpty ? itemId : title;
  }

  /// [text] with each bare `#689` that names one known pull request made a
  /// link, so an update's numbers open the work they are about.
  String linkNumbers(String text) =>
      markPullNumbers(text, (number) => _itemOfPull(number) != null);

  /// The item whose pull request [number] is, or null when no item has it or
  /// two do.
  String? _itemOfPull(int number) {
    final seeded = _seeded;
    if (seeded != null) return seeded.pulls[number];
    final factory = _factory;
    return factory == null ? null : itemOfPull(factory, host, number);
  }

  /// The place [href] opens, or null when it names none this Studio can open:
  /// its words are then drawn as words, never as a dead link.
  Place? placeFor(String href) =>
      placeOfReference(href, host: host, itemOf: _itemOfPull);

  // ── Reading ────────────────────────────────────────────────────────────

  /// Reads the conversation and the watch. A call while a read is in flight
  /// becomes one more read after it, so a delta is never lost.
  Future<void> refresh() {
    if (_disposed || _routes == null) return Future<void>.value();
    final inflight = _inflight;
    if (inflight != null) {
      _readAgain = true;
      return inflight;
    }
    return _inflight = _readAll().whenComplete(() => _inflight = null);
  }

  Future<void> _readAll() async {
    do {
      _readAgain = false;
      await _readOnce(_routes!);
    } while (_readAgain && !_disposed);
  }

  Future<void> _readOnce(MarshalWatchRoutes routes) async {
    try {
      final home = await routes.home();
      if (_disposed) return;
      _home = home;
      _homeFailure = null;
    } catch (error) {
      if (_disposed) return;
      _homeFailure = error;
      // A daemon without the route is a different daemon: what an earlier one
      // said about its agent is not true of it.
      if (_missing(error)) {
        _home = null;
        _watch = null;
        _watchFailure = null;
      }
      _schedule();
      notifyListeners();
      return;
    }
    try {
      final watch = await routes.watch();
      if (_disposed) return;
      _watch = watch;
      _watchFailure = null;
      _readAt = _now();
      _settle(watch);
    } catch (error) {
      if (_disposed) return;
      if (_missing(error)) _watch = null;
      _watchFailure = error;
    }
    _schedule();
    notifyListeners();
  }

  /// Forgets what the read has settled: a press waits for the read, not for the
  /// route's own answer.
  void _settle(MarshalWatch watch) {
    final open = {
      for (final d in watch.decisions)
        if (d.status == MarshalDecisionStatus.marshalDecisionOpen) d.id,
    };
    _sending.removeWhere((id, _) => !open.contains(id));
    _refusals.removeWhere((id, _) => !open.contains(id));
    final watching = {
      for (final c in watch.commitments)
        if (c.status == MarshalCommitmentStatus.marshalCommitmentWatching) c.id,
    };
    _dropFailures.removeWhere((id, _) => !watching.contains(id));
  }

  void _schedule() {
    _again?.cancel();
    _again = null;
    if (_homeFailure != null) return;
    final wait = switch (_home?.agent) {
      CoordinatorAgentState.coordinatorAgentStarting => startingPoll,
      CoordinatorAgentState.coordinatorAgentFailed => failedPoll,
      _ => null,
    };
    if (wait != null) _again = Timer(wait, () => unawaited(refresh()));
  }

  void _fleetMoved() {
    if (_disposed) return;
    final fleet = _fleet!;
    final version = fleet.marshalWatchVersion(host);
    final live = fleet.reach(host) == HostReach.live;
    final moved = version != _fleetVersion;
    final turned = live != _wasLive;
    // A host that goes stale and then unreachable keeps `live` false the
    // whole way, so the page is told when it stops answering too: the
    // conversation's status line says it is reconnecting from then on.
    final down = _hostDown;
    final downTurned = down != _wasDown;
    _fleetVersion = version;
    _wasLive = live;
    _wasDown = down;
    if (moved || (turned && live)) unawaited(refresh());
    if (turned || downTurned) notifyListeners();
  }

  void _storesMoved() {
    if (!_disposed) notifyListeners();
  }

  // ── Pressing ───────────────────────────────────────────────────────────

  /// Presses one option, as the person. It does nothing unless the decision is
  /// open, nothing is in flight and the host is answering.
  Future<void> answer(String decisionId, String optionId) async {
    final routes = _routes;
    final view = decision(decisionId);
    if (routes == null || view == null || !view.canAnswer) return;
    if (!view.options.any((o) => o.id == optionId && o.opensItem == null)) {
      return;
    }
    _sending[decisionId] = optionId;
    _refusals.remove(decisionId);
    notifyListeners();
    try {
      await routes.answer(decisionId, optionId);
    } catch (error) {
      if (_disposed) return;
      _sending.remove(decisionId);
      _refusals[decisionId] = describeFailure(error);
      notifyListeners();
      // The refusal may be that the facts moved: they are read again, so the
      // card does not keep offering what is no longer true.
      await refresh();
      return;
    }
    if (_disposed) return;
    await refresh();
    if (_disposed || _watchFailure != null || _homeFailure != null) return;
    // The bridge settles before it answers, so a read made since that still
    // calls the decision open means the press did not settle it.
    if (_sending.remove(decisionId) != null) notifyListeners();
  }

  /// Pauses the watch, or resumes it.
  Future<void> setPaused(bool paused) async {
    final routes = _routes;
    if (routes == null || !canPause) return;
    _pausing = true;
    _pauseFailure = null;
    notifyListeners();
    try {
      await routes.setPaused(paused);
      await refresh();
    } catch (error) {
      _pauseFailure = describeFailure(error);
    } finally {
      _pausing = false;
      if (!_disposed) notifyListeners();
    }
  }

  /// Stops watching one commitment.
  Future<void> dropCommitment(String id) async {
    final routes = _routes;
    if (routes == null || id.isEmpty || blocked != null) return;
    if (!_dropping.add(id)) return;
    _dropFailures.remove(id);
    notifyListeners();
    try {
      await routes.drop(id);
      await refresh();
    } catch (error) {
      _dropFailures[id] = describeFailure(error);
    }
    _dropping.remove(id);
    if (!_disposed) notifyListeners();
  }

  static DateTime _time(String wire) =>
      DateTime.tryParse(wire) ??
      DateTime.fromMillisecondsSinceEpoch(0, isUtc: true);

  static String _firstOf(List<String?> texts) {
    for (final text in texts) {
      final trimmed = (text ?? '').trim();
      if (trimmed.isNotEmpty) return trimmed;
    }
    return '';
  }

  @override
  void dispose() {
    _disposed = true;
    _again?.cancel();
    _fleet?.removeListener(_fleetMoved);
    _factory?.removeListener(_storesMoved);
    _inbox?.removeListener(_storesMoved);
    super.dispose();
  }
}

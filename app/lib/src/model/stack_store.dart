import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/event_stream.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;
import 'thread_wake.dart';

export 'thread_wake.dart' show ThreadWake;

// The transcript's wire types as the UI names them. `ui/` reads `model/` and
// never reaches into `client/` (test/boundary_test.dart), so the types a row
// switches on are re-exported here rather than imported there.
export '../client/contract.g.dart'
    show
        WireCall,
        WireCompletion,
        WireMessage,
        WireNode,
        WirePlan,
        WireReceipt,
        WireRunEvent,
        WireStep,
        WireTask,
        WireThinking,
        WireTool;

/// What a [StackStore] has: the snapshot it was seeded with, a patch stream it
/// is applying, or neither.
enum StackStatus {
  /// The first snapshot is in flight.
  loading,

  /// The store holds a snapshot and every patch since it.
  ready,

  /// The agent has no stack for this session: the route answered 501.
  unsupported,

  /// The first fetch failed and nothing is held yet.
  error,

  /// The session was closed while idle: the bridge no longer holds it. Only a
  /// store that opens its session says this; an agent's 404 is an [error],
  /// because an agent's session is not something this screen reopens.
  gone,
}

/// What the agent's side puts before a mid-turn steer so the model can tell
/// it from a fresh goal (`steeringEnvelope`, internal/agent/chat.go).
const steeringEnvelope = '[user steering, mid-turn]: ';

/// The last tree each transcript showed, so that one opened again is drawn at
/// once while it is read again. It lives as long as the app.
class StackCache {
  StackCache({this.size = 12});

  /// How many transcripts are kept.
  final int size;

  final _held = <String, _Cached>{};

  /// Whether a tree is held for this transcript.
  bool holds(String host, String sessionId, {int subagentId = 0}) =>
      _held.containsKey('$host/$sessionId/$subagentId');

  /// Keeps [snapshot] for this transcript unless a tree is already held: what a
  /// page showed is never replaced by what was read ahead of one. [etag] is its
  /// validator, empty for a stored transcript.
  void keep(
    String host,
    String sessionId,
    StackSnapshot snapshot, {
    String etag = '',
  }) {
    final key = '$host/$sessionId/0';
    if (_held.containsKey(key)) return;
    final (nodes, wakes) = StackStore._nodesOf(snapshot);
    _put(
      key,
      _Cached(
        nodes,
        snapshot.roots,
        wakes,
        DateTime.now(),
        // A stored transcript's revision means nothing to the live one
        // (spec D3): it names no validator, so it keeps none.
        etag.isEmpty ? 0 : snapshot.rev,
        etag,
      ),
    );
  }

  /// Keeps [value] under [key], dropping the oldest when the cache is full.
  void _put(String key, _Cached value) {
    _held.remove(key);
    _held[key] = value;
    while (_held.length > size) {
      _held.remove(_held.keys.first);
    }
  }
}

class _Cached {
  _Cached(this.nodes, this.roots, this.wakes, this.at, this.rev, this.etag);

  final Map<String, WireNode> nodes;
  final List<String> roots;
  final Map<String, ThreadWake> wakes;
  final DateTime at;
  final int rev;
  final String etag;
}

/// One session transcript's tree, as the bridge relays it.
///
/// The tree is built by the agent (`internal/viewmodel`) and never regrouped
/// here: this store holds the node map and the root order, applies the patches
/// whose base revision is the one it holds, and refetches the snapshot for
/// anything else — a revision gap, a stream replay gap, a reconnect.
///
/// It is a [ChangeNotifier] and imports nothing from Flutter beyond
/// `foundation.dart`, so its rules are plain unit tests (model/README.md).
class StackStore extends ChangeNotifier {
  /// Holds one transcript: the parent's when [subagentId] is 0, a child's
  /// otherwise.
  ///
  /// [fetcher], [reader], [events] and [opener] are the seams a test drives
  /// without a socket; production passes none, and all of them come from
  /// [client].
  ///
  /// [reader] reads the tree, given the validator of the one held or null. A
  /// test may pass [fetcher] instead, which is then asked for the whole tree
  /// every time.
  ///
  /// [saved] reads the stored transcript while [opener] runs. Null reads none.
  /// It is what shows a conversation's messages before its session is open.
  ///
  /// An [opener] is what a session has and an agent has not: the bridge is
  /// asked to open the session before its stream is followed, so a session
  /// that was closed while idle is reopened first (P7 decision 5).
  StackStore(
    BridgeClient client,
    this.sessionId, {
    this.subagentId = 0,
    Future<StackSnapshot> Function(String sessionId, int subagentId)? fetcher,
    Future<StackRead> Function(String sessionId, int subagentId, String? etag)?
    reader,
    this.saved,
    EventStream Function()? events,
    this.opener,
    this.cache,
    String host = '',
  }) : _cacheKey = '$host/$sessionId/$subagentId',
       _reader =
           reader ??
           (fetcher != null
               ? (sessionId, subagentId, _) async =>
                     StackRead(snapshot: await fetcher(sessionId, subagentId))
               : (sessionId, subagentId, etag) => client.stackRead(
                   sessionId,
                   subagentId: subagentId,
                   etag: etag,
                 )),
       _openEvents = events ?? (() => client.sessionEvents(sessionId));

  /// A store that already holds [snapshot]: a screen's fixture, or a host that
  /// was handed a transcript. It opens no stream, and [refresh] does nothing
  /// until it is given a [reader].
  StackStore.seeded(StackSnapshot snapshot)
    : sessionId = snapshot.sessionID,
      subagentId = snapshot.subagentID ?? 0,
      _reader = null,
      saved = null,
      _openEvents = null,
      opener = null,
      cache = null,
      _cacheKey = '' {
    _nodes.addEntries([
      for (final node in snapshot.nodes) MapEntry(node.id, _keep(node)),
    ]);
    _collect(_nodes, snapshot.roots);
    _roots = snapshot.roots;
    _rev = snapshot.rev;
    _status = StackStatus.ready;
  }

  /// The session whose transcript this is.
  final String sessionId;

  /// The child transcript this store holds, 0 for the parent's.
  final int subagentId;

  /// Where the tree is kept for the next time this transcript is opened.
  final StackCache? cache;

  final String _cacheKey;

  /// When what is shown was read, while it is a tree kept from before and the
  /// fresh one has not arrived; null otherwise.
  DateTime? get keptSince => _keptSince;
  DateTime? _keptSince;

  final Future<StackRead> Function(String, int, String?)? _reader;
  final EventStream Function()? _openEvents;

  /// Reads the stored transcript while [opener] runs. Null reads none.
  final Future<SavedTranscript> Function()? saved;

  /// Asks the bridge to open the session, when this store is a session's.
  final Future<void> Function()? opener;

  StackStatus _status = StackStatus.loading;
  int _rev = 0;
  List<String> _roots = const [];
  final _nodes = <String, WireNode>{};

  /// The validator of exactly the tree this store holds, or empty when it
  /// names nothing the bridge still has.
  String _etag = '';

  /// The revision of a tree restored from the cache, kept out of [_rev] until
  /// a 304 says the cached tree is still current.
  int? _restoredRev;

  /// The bridge's words for the last failure, or null.
  String? _failure;

  EventStream? _stream;
  StreamSubscription<StreamEvent>? _events;
  StreamSubscription<void>? _gaps;
  bool _wasLive = false;
  bool _disposed = false;

  /// Whether the opener is in flight: the stream and the fetch wait for it.
  bool _opening = false;

  Future<void>? _inflight;
  bool _again = false;
  int _generation = 0;

  /// The revision the store holds; 0 before the first snapshot.
  int get rev => _rev;

  /// The store's generation: it moves when a fetch starts and when the store
  /// is disposed, so a projection that caches what it read can tell an index
  /// of an older generation from the one the store holds now.
  int get generation => _generation;

  /// Whether the store was disposed: it follows nothing and asks for nothing,
  /// and what it holds stays, so a projection still reads the last snapshot.
  bool get disposed => _disposed;

  /// The root node ids, in transcript order.
  List<String> get roots => List<String>.unmodifiable(_roots);

  /// What the store has.
  StackStatus get status => _status;

  /// Whether the session cannot be written to yet: its first read is still in
  /// flight, or it is a session store showing a kept saved tree while its
  /// opener runs. False for a seeded store, which follows no session, and
  /// false once the live tree has replaced the saved one or the opening
  /// failed, so a failure never keeps a person from trying to send.
  bool get connecting =>
      _openEvents != null &&
      (_status == StackStatus.loading ||
          opener != null && _keptSince != null && _status == StackStatus.ready);

  /// The bridge's words for the last failure, or null (P7 decision 7).
  ///
  /// A screen says these in place of its own sentence, so a refusal that names
  /// the reason — a session's owner, say — is not replaced by a generic one.
  String? get failure => _failure;

  /// The band node's id: pinned outside the roots, so a transcript walk skips
  /// it while the store still holds what it carries.
  static const String bandId = 'band';

  /// The messages the agent has not read yet, oldest first, as the bridge
  /// holds them. Empty for a daemon that does not say.
  List<String> get waiting => _nodes[bandId]?.band?.waiting ?? const [];

  /// The node with [id], or null when the tree does not hold it.
  WireNode? node(String id) => _nodes[id];

  /// One tool call as the transcript holds it, by the node it appeared in and
  /// the call's own identity: the evidence a conversation card is keyed to
  /// (plan 08-conversation-cards).
  ///
  /// A call id that is missing, or one the node's tool row does not carry,
  /// is null rather than a guess at another call. A call's identity is
  /// preserved exactly as the bridge named it, so a card never loses which
  /// call it came from.
  WireCall? call(String nodeId, String callId) {
    final id = nodeId.trim();
    final call = callId.trim();
    if (id.isEmpty || call.isEmpty) return null;
    final node = _nodes[id];
    final tool = node?.tool;
    if (tool == null) return null;
    for (final entry in tool.calls ?? const <WireCall>[]) {
      if (entry.callID == call) return entry;
    }
    return null;
  }

  /// Every node the tree holds, in no particular order.
  Iterable<WireNode> get nodes => _nodes.values;

  /// How many nodes the tree holds.
  int get length => _nodes.length;

  /// Starts following the session: the first snapshot, then its patches.
  ///
  /// A second call while running does nothing, so a screen that rebuilds does
  /// not open a second stream.
  ///
  /// A store given an [opener] is opened first, and only then does it follow:
  /// the first event stream must not race the reopening (P7 decision 5).
  void start() {
    if (_stream != null || _opening) return;
    final open = _openEvents;
    // A seeded store was handed its transcript and has no session to follow.
    if (open == null) return;
    _restore();
    if (opener == null) {
      _follow(open);
      unawaited(refresh());
      return;
    }
    unawaited(_openThenFollow(open));
  }

  /// Runs the opener again, then opens the stream if it is not open and
  /// refetches (P7 decision 5). A store with no opener has nothing to reopen.
  Future<void> reopen() async {
    if (opener == null || _opening) return;
    final open = _openEvents;
    if (open == null) return;
    await _openThenFollow(open);
  }

  /// Opens the session, and follows it once the bridge has answered: a session
  /// it could not open holds no transcript to read.
  ///
  /// When nothing is held, the stored transcript is read while the opener
  /// runs, so its messages show at once (spec F1); the live tree replaces them
  /// when it arrives.
  Future<void> _openThenFollow(EventStream Function() open) async {
    _opening = true;
    if (_keptSince == null) {
      _setStatus(StackStatus.loading);
    } else {
      _setStatus(StackStatus.ready);
    }
    if (_nodes.isEmpty) unawaited(_readSaved());
    final opened = await _open();
    _opening = false;
    if (!opened || _disposed) return;
    _follow(open);
    await refresh();
  }

  /// Reads the stored transcript while the session opens, and adopts it when
  /// it answers "saved" and the store still holds nothing.
  Future<void> _readSaved() async {
    final saved = this.saved;
    if (saved == null) return;
    final SavedTranscript answer;
    try {
      answer = await saved();
    } catch (_) {
      return;
    }
    if (_disposed || _nodes.isNotEmpty) return;
    // A live answer that arrived first is the transcript, even when it is
    // empty: a late saved answer must not replace it, or the store would look
    // kept and wait for a live read that has already happened.
    if (_status == StackStatus.ready && _keptSince == null) return;
    if (answer.state != 'saved') return;
    final stack = answer.stack;
    if (stack == null) return;
    _nodes
      ..clear()
      ..addEntries([
        for (final node in stack.nodes) MapEntry(node.id, _keep(node)),
      ]);
    _collect(_nodes, stack.roots);
    _roots = stack.roots;
    // A saved transcript carries no revision the live one can be compared
    // with, so the first live answer replaces it whole (spec D3).
    _rev = 0;
    _etag = '';
    _restoredRev = null;
    _keptSince = DateTime.now();
    // A failed open that answered first keeps its failure and its words:
    // the saved messages stay under it, with *Try again* (spec F3).
    if (_status == StackStatus.loading) _status = StackStatus.ready;
    notifyListeners();
  }

  /// Asks the bridge to open the session, keeping its words when it refuses.
  /// False means nothing was opened.
  Future<bool> _open() async {
    final opener = this.opener;
    if (opener == null) return true;
    try {
      await opener();
    } catch (error) {
      if (_disposed) return false;
      _failure = error is BridgeFailure ? describeFailure(error) : null;
      _setStatus(StackStatus.error);
      return false;
    }
    if (_disposed) return false;
    _failure = null;
    return true;
  }

  /// Opens the session's stream and follows it. The snapshot is the caller's
  /// to ask for, once it knows there is a session to read.
  void _follow(EventStream Function() open) {
    final existing = _stream;
    if (existing != null) {
      // A stream that was stopped — a refused token that has since been
      // renewed — is started again. Reopening otherwise hands back a store
      // that never receives another patch: the listeners are still attached,
      // so nothing else would notice.
      if (existing.state.value == StreamState.stopped) existing.start();
      return;
    }
    final stream = _stream = open();
    _events = stream.events.listen(_onEvent);
    _gaps = stream.gaps.listen((_) => onStreamGap());
    stream.state.addListener(_onStreamState);
    stream.start();
  }

  /// Sets [status], telling the screen only about a change.
  void _setStatus(StackStatus status) {
    if (_status == status) return;
    _status = status;
    notifyListeners();
  }

  /// Draws the tree kept from before. It carries no revision, so the first
  /// patch asks for the whole tree rather than being applied to an old one.
  void _restore() {
    final kept = cache?._held[_cacheKey];
    if (kept == null || _status != StackStatus.loading || _nodes.isNotEmpty) {
      return;
    }
    _nodes.addAll(kept.nodes);
    _wakes.addAll(kept.wakes);
    _roots = kept.roots;
    _keptSince = kept.at;
    _etag = kept.etag;
    _restoredRev = kept.rev;
    _status = StackStatus.ready;
  }

  void _remember() {
    final cache = this.cache;
    if (cache == null || _status != StackStatus.ready || _keptSince != null) {
      return;
    }
    cache._put(
      _cacheKey,
      _Cached(
        Map.of(_nodes),
        _roots,
        Map.of(_wakes),
        DateTime.now(),
        _rev,
        _etag,
      ),
    );
  }

  /// Stops following the session: the stream is closed and no patch is taken.
  /// What the store holds stays, so a screen that comes back redraws at once.
  void stop() {
    _remember();
    final stream = _stream;
    _stream = null;
    stream?.state.removeListener(_onStreamState);
    stream?.stop();
    unawaited(_events?.cancel());
    unawaited(_gaps?.cancel());
    _events = null;
    _gaps = null;
    _wasLive = false;
  }

  /// Refetches the snapshot: one at a time, with a request made while one is
  /// in flight folded into a single follow-up.
  Future<void> refresh() {
    if (_disposed) return Future<void>.value();
    final inflight = _inflight;
    if (inflight != null) {
      _again = true;
      return inflight;
    }
    final generation = ++_generation;
    return _inflight = _load(generation).whenComplete(() {
      _inflight = null;
    });
  }

  Future<void> _load(int generation) async {
    do {
      _again = false;
      await _fetchOnce(generation);
    } while (_again && !_disposed);
  }

  Future<void> _fetchOnce(int generation) async {
    final read = _reader;
    if (read == null) return;
    final before = _rev;
    final StackRead answer;
    try {
      answer = await read(sessionId, subagentId, _etag.isEmpty ? null : _etag);
    } on BridgeFailure catch (failure) {
      if (_disposed || generation != _generation) return;
      if (failure.status == 501) {
        // The agent has no stack for this transcript; asking again cannot
        // change that.
        _nodes.clear();
        _roots = const [];
        _rev = 0;
        _etag = '';
        _restoredRev = null;
        _failure = null;
        _status = StackStatus.unsupported;
        notifyListeners();
        return;
      }
      if (failure.status == 404 && opener != null) {
        // Decision 6: a session the bridge no longer holds. An agent's 404
        // stays an error, because an agent's session is not reopened here.
        _gone();
        return;
      }
      // The bridge's words are for a session's screen (P7 decision 7): an
      // agent's store has its own sentence, and a session's keeps them.
      _failed(opener == null ? null : describeFailure(failure));
      return;
    } catch (_) {
      if (_disposed || generation != _generation) return;
      // A transport exception is not the bridge speaking: a raw `toString()`
      // is not the design system's plain words, so the screen says its own.
      _failed(null);
      return;
    }
    if (_disposed || generation != _generation) return;
    final snapshot = answer.snapshot;
    if (snapshot == null) {
      // The bridge answered that the tree held is the one it names: the
      // cached tree is still current, and nothing else changes.
      if (_restoredRev != null) _rev = _restoredRev!;
      _restoredRev = null;
      if (answer.etag.isNotEmpty) _etag = answer.etag;
      _failure = null;
      _status = StackStatus.ready;
      _keptSince = null;
      _remember();
      notifyListeners();
      return;
    }
    if (snapshot.rev < _rev && _rev > before) {
      // The fetch started before a patch landed and answered a tree older than
      // the one already held: a slow snapshot must not rewind a patch that
      // arrived while it was in flight, and an idle session may never send
      // another trigger to recover. What is newer wins.
      return;
    }
    // A lower revision with no patch in between is not an old answer: the
    // agent's process was replaced, and a new one numbers its tree from 1.
    _nodes
      ..clear()
      ..addEntries([
        for (final node in snapshot.nodes) MapEntry(node.id, _keep(node)),
      ]);
    _collect(_nodes, snapshot.roots);
    _roots = snapshot.roots;
    _rev = snapshot.rev;
    _etag = answer.etag;
    _restoredRev = null;
    _failure = null;
    _status = StackStatus.ready;
    _keptSince = null;
    _remember();
    notifyListeners();
  }

  /// A failed fetch keeps a snapshot already held; only a store that holds
  /// nothing reports it, and the next event tries again. A store that shows a
  /// kept tree while its session opens reports a failure too: the messages
  /// stay, and the screen says it could not connect.
  void _failed(String? message) {
    if (_status == StackStatus.ready &&
        !(opener != null && _keptSince != null)) {
      return;
    }
    _failure = message;
    _status = StackStatus.error;
    notifyListeners();
  }

  /// The bridge no longer holds this session (P7 decision 6): it was closed
  /// while idle. What is held, if anything, stays — a transcript read is never
  /// thrown away — and the screen offers to open it again.
  void _gone() {
    // A live tree shown as ready is left as it is; a kept saved tree is not
    // live, so a 404 for it records that this session has to be reopened.
    if (_status == StackStatus.ready && _keptSince == null) return;
    if (_status == StackStatus.gone) return;
    _failure = null;
    _status = StackStatus.gone;
    notifyListeners();
  }

  /// Applies one update from the session stream, as `session/update` carries
  /// it.
  ///
  /// An update that is not a patch for this transcript is ignored; a patch
  /// whose base revision is not the store's triggers a snapshot fetch and is
  /// otherwise discarded, which is the only way to be sure nothing was
  /// skipped.
  void onUpdate(Object? update) {
    if (_disposed || update is! Map) return;
    final kind = update['kind'];
    if (kind == 'session_telemetry') {
      unawaited(refresh());
      return;
    }
    if (kind != 'stack_patch') return;
    final StackPatch patch;
    try {
      patch = StackPatch.fromJson(Map<String, dynamic>.from(update));
    } catch (_) {
      // A malformed patch is not a patch: refetch rather than guess.
      unawaited(refresh());
      return;
    }
    // One stream carries every transcript's patches; each store takes its
    // own.
    if ((patch.subagentID ?? 0) != subagentId) return;
    _applyPatch(patch);
  }

  /// The stream could not replay from where this client was: what the store
  /// holds may have missed something, so it refetches.
  void onStreamGap() => unawaited(refresh());

  /// The stream is live again after a drop. A reconnect may have skipped
  /// patches, so the snapshot — not the patch — is the authority.
  void onStreamLive() => unawaited(refresh());

  void _applyPatch(StackPatch patch) {
    switch (_status) {
      case StackStatus.unsupported:
        return;
      case StackStatus.error:
        // Nothing is held and there is no retry timer: a patch cannot be
        // applied to anything. What asks again is the next telemetry update,
        // a reconnect or a stream gap, or the screen's Try again — not this
        // patch, which would fetch once per patch for as long as the route
        // kept failing.
        return;
      case StackStatus.gone:
        // The bridge no longer holds this session, so nothing is followed and
        // the screen's Reopen is what asks for it again (P7 decisions 5–6).
        return;
      case StackStatus.loading:
        // The snapshot in flight may or may not include this patch. Whatever
        // it returns is the authority; ask for one more look afterwards.
        unawaited(refresh());
        return;
      case StackStatus.ready:
        break;
    }
    if (patch.rev <= _rev) return;
    if (patch.baseRev != _rev) {
      unawaited(refresh());
      return;
    }
    final nodes = Map<String, WireNode>.of(_nodes);
    for (final node in patch.upsert ?? const <WireNode>[]) {
      nodes[node.id] = _keep(node);
    }
    for (final id in patch.remove ?? const <String>[]) {
      nodes.remove(id);
    }
    _collect(nodes, patch.roots);
    _nodes
      ..clear()
      ..addAll(nodes);
    _roots = patch.roots;
    _rev = patch.rev;
    // A patched tree is not the tree any validator names.
    _etag = '';
    _restoredRev = null;
    notifyListeners();
  }

  /// Drops every node the roots do not reach, so a removed subtree leaves
  /// nothing behind (the Svelte store's rule, stack.ts).
  ///
  /// The band is kept whether or not a root reaches it: the agent pins it out
  /// of the roots because it is a projection rather than a transcript row, and
  /// a client reads it — the active todo, and the running cards a live
  /// subagent appears in as `sub:<id>`. Dropping it made a snapshot and a
  /// patch disagree about what the store holds.
  static void _collect(Map<String, WireNode> nodes, List<String> roots) {
    final seen = <String>{};
    final stack = <String>[...roots];
    while (stack.isNotEmpty) {
      final id = stack.removeLast();
      if (!seen.add(id)) continue;
      for (final child in nodes[id]?.children ?? const <String>[]) {
        stack.add(child);
      }
    }
    nodes.removeWhere((id, node) => !seen.contains(id) && node.band == null);
  }

  void _onEvent(StreamEvent event) {
    Object? decoded;
    try {
      decoded = jsonDecode(event.data);
    } catch (_) {
      return;
    }
    if (decoded is! Map) return;
    // The bridge's own envelope, before the JSON-RPC notification's.
    // `bridge_restarted` says the agent's process was replaced while this
    // stream stayed open: the new one sends no patch until its tree is asked
    // for.
    if (decoded['type'] == 'connected' ||
        decoded['type'] == 'replay_overflow' ||
        decoded['type'] == 'bridge_restarted') {
      onStreamLive();
      return;
    }
    if (decoded['method'] != 'session/update') return;
    final params = decoded['params'];
    if (params is! Map) return;
    final update = params['update'];
    if (update is Map) onUpdate(update);
  }

  /// The stream going live again after a drop may have missed patches.
  void _onStreamState() {
    final live = _stream?.state.value == StreamState.live;
    if (live && !_wasLive) onStreamLive();
    _wasLive = live;
  }

  /// The turns a thread's daemon started, by their prompt's node.
  final _wakes = <String, ThreadWake>{};

  /// The wake-up the prompt [id] is, or null when it is anything else.
  ThreadWake? wakeUp(String id) => _wakes[id];

  /// [node] as the store holds it. A wake-up's prompt is replaced by the line
  /// it is drawn as, so what the daemon told the agent, and the ids in it,
  /// reach no row, search, copy or inspector.
  WireNode _keep(WireNode node) => _project(node, _wakes);

  /// A snapshot as a store holds it: its nodes, keyed by id, and the wake-ups
  /// read out of them.
  static (Map<String, WireNode>, Map<String, ThreadWake>) _nodesOf(
    StackSnapshot snapshot,
  ) {
    final wakes = <String, ThreadWake>{};
    final nodes = <String, WireNode>{
      for (final node in snapshot.nodes) node.id: _project(node, wakes),
    };
    _collect(nodes, snapshot.roots);
    return (nodes, wakes);
  }

  /// [node] as the store holds it, with its wake-up recorded in [wakes].
  static WireNode _project(WireNode node, Map<String, ThreadWake> wakes) {
    var message = node.message;
    if (message != null &&
        message.role == 'user' &&
        message.contentType?.trim().toLowerCase() == 'steering' &&
        message.content.startsWith(steeringEnvelope)) {
      // The words are the person's: what marks them for the model is not.
      node = WireNode.fromJson({
        ...node.toJson(),
        'message': {
          ...message.toJson(),
          'content': message.content.substring(steeringEnvelope.length),
        },
      });
      message = node.message;
    }
    final wake =
        message == null ||
            message.role != 'user' ||
            message.contentType?.trim().toLowerCase() == 'steering'
        ? null
        : ThreadWake.of(message.content);
    if (wake == null) {
      wakes.remove(node.id);
      return node;
    }
    wakes[node.id] = wake;
    return WireNode.fromJson({
      ...node.toJson(),
      'message': {...message!.toJson(), 'content': wake.words},
    });
  }

  /// The plain text of one node: what selecting it copies.
  ///
  /// It is the projection the rows draw, never a re-derivation of the tree:
  /// a step row is its headline and narration, a tool row is what each call
  /// said, a message row is its content. A row that names itself keeps that
  /// name here too — a thinking row's `Thinking` leads its text — so every
  /// line a row draws is found in the text a selection copies.
  String plainText(String nodeId) {
    final node = _nodes[nodeId];
    if (node == null) return '';
    final parts = <String>[];
    void add(String? text) {
      final value = text?.trim() ?? '';
      if (value.isEmpty) return;
      parts.add(value);
    }

    final message = node.message;
    if (message != null) add(_wakes[nodeId]?.text ?? message.content);
    final step = node.step;
    if (step != null) {
      add(step.headline);
      add(step.label);
      add(step.rest);
      for (final narration in step.narration ?? const <String>[]) {
        add(narration);
      }
      for (final thought in step.thoughts ?? const <WireThought>[]) {
        add(thought.text);
      }
    }
    final tool = node.tool;
    if (tool != null) {
      for (final call in tool.calls ?? const <WireCall>[]) {
        add(call.summaryLine);
        add(call.summary);
        add(call.target);
        add(call.output);
        add(call.error);
        for (final line in call.tail ?? const <String>[]) {
          add(line);
        }
      }
      final running = tool.running;
      if (running != null) {
        add(running.subject);
        add(running.target);
        add(running.output);
      }
    }
    final completion = node.completion;
    if (completion != null) {
      add(completion.label);
      add(completion.outcome);
      add(completion.summary);
      add(completion.output);
      add(completion.report);
      add(completion.error);
    }
    final thinking = node.thinking;
    if (thinking != null) {
      // The row names itself on its first drawn line (design-system.md §5), so
      // the copy keeps that lead: a projection without it would put every
      // drawn line's offsets a word short of where they really are.
      add('Thinking');
      add(thinking.text);
    }
    final runEvent = node.runEvent;
    if (runEvent != null) {
      add(runEvent.title);
      add(runEvent.detail);
      add(runEvent.body);
    }
    final plan = node.plan;
    if (plan != null) add(plan.activeText);
    final band = node.band;
    if (band != null) add(band.active);
    final receipt = node.receipt;
    if (receipt != null) {
      add(
        [
          '${receipt.steps} steps',
          '${receipt.tools} calls',
          '${receipt.files} files',
          ?receipt.usage,
        ].join(' · '),
      );
    }
    return parts.join('\n');
  }

  @override
  void dispose() {
    _disposed = true;
    _generation++;
    stop();
    super.dispose();
  }
}

import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/foundation.dart' show listEquals;
import 'package:flutter/gestures.dart'
    show PointerDeviceKind, PointerScrollEvent, PointerSignalEvent;
import 'package:flutter/rendering.dart' show ScrollDirection;

import '../../model/age.dart';
import '../../model/factory_job.dart';
import '../../model/factory_store.dart';
import '../../model/general_model.dart';
import '../../model/hooks_model.dart';
import '../../model/place.dart';
import '../../model/reference_links.dart';
import '../../model/inbox_model.dart' as model;
import '../../model/selection.dart';
import '../../model/stack_store.dart';
import '../../model/thread_view_state.dart';
import '../../model/transcript_activity.dart';
import '../../model/transcript_reading.dart';
import '../../model/turn_progress.dart';
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import '../scope/studio_scope.dart';
import 'hook_turn.dart';
import 'link_scope.dart';
import 'selection_layer.dart';
import 'transcript_scroll.dart';

/// One row of the flattened transcript: a node, and how deep it sits.
@immutable
class TranscriptRow {
  const TranscriptRow(this.id, this.depth);

  /// The node this row draws.
  final String id;

  /// 0 for a turn, 1 for what it holds.
  final int depth;

  @override
  bool operator ==(Object other) =>
      other is TranscriptRow && other.id == id && other.depth == depth;

  @override
  int get hashCode => Object.hash(id, depth);

  @override
  String toString() => 'TranscriptRow($id, $depth)';
}

/// The rows a transcript draws, in order: the roots, each followed by its
/// children unless the user folded it away.
///
/// The tree is the agent's. This walks it; it never regroups it (spec
/// decision 2).
List<TranscriptRow> flattenRows(StackStore store, ThreadViewState view) {
  final rows = <TranscriptRow>[];
  void walk(String id, int depth) {
    final node = store.node(id);
    if (node == null) return;
    if (node.kind != 'band' && node.kind != 'turn') {
      rows.add(TranscriptRow(id, depth));
    }
    if (view.folded(id)) return;
    for (final child in node.children ?? const <String>[]) {
      walk(child, depth + 1);
    }
  }

  for (final root in store.roots) {
    walk(root, 0);
  }
  return rows;
}

/// The nodes the transcript's find matches, in the transcript's own order:
/// every source node whose plain text holds [query], folded content
/// included (design.md D4).
///
/// It walks the tree the store holds rather than the rows that are drawn, so
/// a row the person folded away and a call inside a collapsed group are
/// still found, by their source node. A query that is empty matches
/// nothing, and the match is the node's own text rather than a drawing of
/// it: nothing is inferred from what happens to be visible.
List<String> transcriptMatches(StackStore store, String query) {
  final needle = query.trim().toLowerCase();
  if (needle.isEmpty) return const <String>[];
  final ids = <String>[];
  void walk(String id) {
    final node = store.node(id);
    if (node == null) return;
    if (node.kind != 'band' && node.kind != 'turn') {
      if (store.plainText(id).toLowerCase().contains(needle)) ids.add(id);
    }
    for (final child in node.children ?? const <String>[]) {
      walk(child);
    }
  }

  for (final root in store.roots) {
    walk(root);
  }
  return ids;
}

/// The nodes one landmark kind names, in the transcript's own order: the
/// person's own words, a failure, an approval, a report or a change to the
/// files (design.md D4).
///
/// It walks the whole tree, so a landmark inside folded content or a
/// collapsed group is still found by its source node.
List<String> landmarkNodes(StackStore store, TranscriptLandmark kind) {
  final ids = <String>[];
  void walk(String id) {
    final node = store.node(id);
    if (node == null) return;
    if (node.kind != 'band' && node.kind != 'turn' && _isLandmark(node, kind)) {
      ids.add(id);
    }
    for (final child in node.children ?? const <String>[]) {
      walk(child);
    }
  }

  for (final root in store.roots) {
    walk(root);
  }
  return ids;
}

/// Every landmark the previous and next browse keys land on, in the
/// transcript's own order: the person's own words, a failure, an approval, a
/// report and a change to the files, each node once and by the first kind
/// it is (design.md D4).
List<String> landmarkNodesOfEveryKind(StackStore store) {
  final ids = <String>[];
  void walk(String id) {
    final node = store.node(id);
    if (node == null) return;
    if (node.kind != 'band' && node.kind != 'turn') {
      for (final kind in TranscriptLandmark.values) {
        if (!_isLandmark(node, kind)) continue;
        ids.add(id);
        break;
      }
    }
    for (final child in node.children ?? const <String>[]) {
      walk(child);
    }
  }

  for (final root in store.roots) {
    walk(root);
  }
  return ids;
}

/// Whether [node] is the landmark [kind] names.
bool _isLandmark(WireNode node, TranscriptLandmark kind) => switch (kind) {
  TranscriptLandmark.instruction => _isInstruction(node),
  TranscriptLandmark.error => _isError(node),
  TranscriptLandmark.approval => _isApproval(node),
  TranscriptLandmark.report => _isReport(node),
  TranscriptLandmark.fileChange => changesFiles(node),
};

/// Whether [node] is what the person sent: a user message.
bool _isInstruction(WireNode node) =>
    node.kind == 'message' &&
    (node.message?.role ?? '').trim().toLowerCase() == 'user';

/// Whether [node] is a failure: a failed call, a failed completion or a
/// diagnostic the session reported about itself. A steering interruption is
/// not a failure (design.md D4).
bool _isError(WireNode node) {
  for (final call in node.tool?.calls ?? const <WireCall>[]) {
    if (call.failed == true) return true;
    if ((call.error ?? '').trim().isNotEmpty) return true;
    if (call.exitCode != null && call.exitCode != 0) return true;
  }
  final completion = node.completion;
  if (completion != null && completion.failed == true) {
    final outcome = completion.outcome.trim().toLowerCase();
    if (outcome != 'cancelled' &&
        outcome != 'canceled' &&
        outcome != 'interrupted' &&
        outcome != 'stopped' &&
        outcome != 'aborted') {
      return true;
    }
  }
  final event = node.runEvent;
  if (event != null) {
    final severity = (event.severity ?? '').trim().toLowerCase();
    if (severity == 'error' || severity == 'warn' || severity == 'warning') {
      return true;
    }
    if (event.kind.trim().toLowerCase() == 'verifyfailed') return true;
  }
  final message = node.message;
  if (message != null && message.role == 'system') return true;
  return false;
}

/// Whether [node] carried an approval: a call the session asked about, or
/// was refused. A call needing no approval carried none.
bool _isApproval(WireNode node) {
  for (final call in node.tool?.calls ?? const <WireCall>[]) {
    final approval = (call.approval ?? '').trim().toLowerCase();
    if (approval.isNotEmpty && approval != 'not_required') return true;
  }
  return false;
}

/// Whether [node] is a report: a final answer, or a completion that
/// reported one back.
bool _isReport(WireNode node) {
  if (node.kind == 'final') return true;
  final completion = node.completion;
  if (completion != null && (completion.report ?? '').trim().isNotEmpty) {
    return true;
  }
  return false;
}

/// Unfolds every ancestor of [nodeId] the person folded away and opens the
/// activity group holding it, so a match, a landmark or a plan step inside
/// folded content is drawn where it is (design.md D4).
///
/// It answers whether the tree holds the node: a node the tree does not
/// hold is left alone rather than revealing nothing.
bool revealNode(StackStore store, ThreadViewState view, String nodeId) {
  if (store.node(nodeId) == null) return false;
  bool unfoldTo(String parentId) {
    final node = store.node(parentId);
    if (node == null) return false;
    final children = node.children ?? const <String>[];
    for (final child in children) {
      if (child == nodeId) {
        if (view.folded(parentId)) view.toggleFold(parentId);
        return true;
      }
      if (unfoldTo(child)) {
        if (view.folded(parentId)) view.toggleFold(parentId);
        return true;
      }
    }
    return false;
  }

  for (final root in store.roots) {
    if (root == nodeId) break;
    if (unfoldTo(root)) break;
  }
  // The activity group holding the node opens, so a match inside a
  // collapsed group is drawn: the group is found in the rows the unfolded
  // tree draws.
  final order = [for (final row in flattenRows(store, view)) row.id];
  for (final group in projectActivity(store, order)) {
    if (!group.ids.contains(nodeId)) continue;
    if (group.kind != ActivityKind.diagnostics &&
        (group.isGrouped || group.count > 1)) {
      view.expandGroup(group.firstId);
    }
    break;
  }
  if (view.density == Density.reading) {
    revealReading(store, view, nodeId);
  } else {
    // Everything: open the thought line that holds a match.
    final node = store.node(nodeId);
    if (node != null) {
      if (node.kind == 'thinking') {
        view.revealOpen(
          isLiveThinking(node) ? liveThoughtKey : thoughtsKey(nodeId),
        );
      } else if (node.kind == 'step') {
        final needle = view.findQuery.trim().toLowerCase();
        if (needle.isNotEmpty &&
            (node.step?.thoughts ?? const []).any(
              (thought) =>
                  thought.text.trim().isNotEmpty &&
                  thought.text.toLowerCase().contains(needle),
            )) {
          view.revealOpen(thoughtsKey(nodeId));
        }
      }
    }
  }
  return true;
}

/// The transcript (design-system.md §5): a lazily built list over the store's
/// tree, drawing each node with the row for its kind at the view's density.
///
/// It follows the live end while the user is at the end. Scrolling up stops
/// following and shows one "Jump to live" control carrying the live headline;
/// returning to the end, or taking that control, resumes (decision 6).
/// Whether [store] has read its session and it holds nothing to draw.
bool saidNothing(StackStore store, ThreadViewState view) =>
    store.status == StackStatus.ready && flattenRows(store, view).isEmpty;

/// What a conversation with a message box says about its agent. A transcript
/// without one passes null and draws no status line.
@immutable
class TranscriptProgress {
  const TranscriptProgress({
    this.connected = true,
    this.external = false,
    this.agentName = 'Marshal',
  });

  final bool connected;
  final bool external;

  /// Who reads a message added to running work.
  final String agentName;

  @override
  bool operator ==(Object other) =>
      other is TranscriptProgress &&
      other.connected == connected &&
      other.external == external &&
      other.agentName == agentName;

  @override
  int get hashCode => Object.hash(connected, external, agentName);
}

class Transcript extends StatefulWidget {
  const Transcript({
    super.key,
    required this.store,
    required this.view,
    this.hooks,
    this.unsentText,
    this.selection,
    this.asks = const [],
    this.onAnswer,
    this.now,
    this.onOpenNode,
    this.onOpenHandoff,
    this.onOpenAssignment,
    this.onRetryAssignment,
    this.onOpenSubagent,
    this.accessory,
    this.turnHeader,
    this.turnFooter,
    this.tail,
    this.empty,
    this.restAtTail = false,
    this.workHeading,
    this.links,
    this.flush = false,
    this.asksFlush = false,
    this.asksNameHost = true,
    this.running,
    this.factory,
    this.job,
    this.onOpenChanges,
    this.home,
    this.onRunAgain,
    required this.kind,
    this.preferences,
    this.progress,
  });

  /// What the conversation says about its agent. Null draws no status line.
  final TranscriptProgress? progress;

  /// The host and project this conversation's references are read in; a null
  /// project is the whole host, as Marshal's own conversation is. Null draws
  /// links as words, unless the work item of a factory worker says where it is.
  final ({String host, String? project})? home;

  /// Sends a stopped turn's request again. Null draws no button.
  final void Function(String text)? onRunAgain;

  /// Whether the session is working: false says every turn has finished, true
  /// that the last one is running until its answer lands, and null that only
  /// the tree's live nodes say.
  final bool? running;

  /// Whose transcript this is. The transcript of a session the factory lists
  /// as a worker's is a worker's whatever is said here.
  final TranscriptKind kind;

  /// Where the person's choice of layout is kept. Null reads the Studio's own,
  /// when there is one above this widget.
  final GeneralPreferences? preferences;

  /// Where a factory worker's work item is read from. Null reads the Studio's
  /// own, when there is one above this widget.
  final FactoryStore? factory;

  /// The work item's job, when the caller has read it already.
  final FactoryJob? job;

  /// Opens the work item whose changes a factory worker's card links to. Null
  /// leaves the link out.
  final void Function(String host, String itemID)? onOpenChanges;

  /// The session's tree.
  final StackStore store;

  /// The words of a failed message the caller already draws, which is then
  /// not drawn a second time.
  final String? unsentText;

  /// The user's choices: density, folds, cursor, and whether it follows.
  final ThreadViewState view;

  /// The agent's hook management model, when its host offers one: HookTurn
  /// reads its visibility preference and offers management actions.
  final HooksModel? hooks;

  /// The text selection across the transcript. Null gives this transcript its
  /// own, which it disposes with itself.
  final TranscriptSelection? selection;

  /// The asks waiting in this thread, pinned at the step that raised each
  /// (spec decision 9).
  final List<model.Ask> asks;

  /// Whether a pinned ask starts at the column's own edge, as a talk with
  /// Marshal draws it. An agent's transcript sets it in under the row that
  /// raised it.
  final bool asksFlush;

  /// Whether a pinned ask says which host it is on.
  final bool asksNameHost;

  /// Answers an ask where it is pinned.
  final AnswerAsk? onAnswer;

  /// What a waiting time is measured against.
  final DateTime? now;

  /// Opens a node's detail. Null leaves rows that are not controls plain.
  final void Function(String nodeId)? onOpenNode;

  /// Opens the coordinated task this thread handed work to. Null leaves the
  /// handoff's link out rather than drawing one that goes nowhere.
  final void Function(Place place)? onOpenHandoff;

  /// Opens one assignment's thread — the worker's, or the thread that was
  /// linked. Null leaves a row without a link.
  final void Function(Place place)? onOpenAssignment;

  /// Retries one failed assignment, by its identity, and nothing else. The
  /// future finishing is what the band's control waits on, so the retry shows
  /// as pending until the answer comes. Null leaves the failure a fact
  /// rather than an action.
  final Future<void> Function(String assignmentId)? onRetryAssignment;

  /// Opens the subagent a row started, by its id (agent control, decision 1).
  /// Null leaves the row without the affordance rather than drawing one that
  /// goes nowhere.
  final void Function(int subagentId)? onOpenSubagent;

  /// A caller-supplied accessory drawn above the row original transcript
  /// evidence belongs to (plan 08-conversation-cards task 2): given a node id
  /// the tree holds, it returns the widget to draw for that evidence — the
  /// conversation cards Marshal resolved for it — or null for nothing.
  ///
  /// It is keyed to the node itself, so a card is drawn once at the message
  /// or call it was attached to and never moved to a parent message or
  /// inferred from time proximity. Null leaves every default caller exactly
  /// as it was: no accessory, no extra row and no folded content changed.
  final Widget? Function(String nodeId)? accessory;

  /// What replaces a turn's prompt, given the prompt's own node, or null to
  /// draw it as the person's words (marshal-always-on D18). It is how a turn
  /// the bridge started is not shown as something a person said.
  final Widget? Function(BuildContext context, WireNode prompt)? turnHeader;

  /// What is drawn after everything one turn holds, by the turn's own id, or
  /// null for nothing: a question that turn raised.
  final Widget? Function(BuildContext context, String turnId)? turnFooter;

  /// What is drawn after the last turn, or alone when there is none.
  final Widget? tail;

  /// What is drawn in place of the rows when there are none, above any asks
  /// and [tail]: a transcript that could not be read says why while the
  /// thread's card and asks stay reachable (spec F4).
  final Widget? empty;

  /// Whether [tail] is what the transcript opens on: a finished one is then
  /// put at its end rather than at its last answer.
  final bool restAtTail;

  /// What a turn's work line says and opens in place of its own words, or
  /// null to keep them: what a turn of a talk saved. The fold keeps its own
  /// control.
  final ({String words, VoidCallback open})? Function(
    List<String> nodeIds,
    int? duration,
  )?
  workHeading;

  /// How links in the agent's prose are found and followed, when the caller
  /// has its own rule. Null follows [home]'s references.
  final TranscriptLinks? links;

  /// Whether a turn's rows sit at the column's edge rather than indented under
  /// their prompt: a conversation whose turns are mostly the agent's own has no
  /// prompt to hang them from.
  final bool flush;

  /// The node id an accessory is asked for at the handoff boundary: the
  /// boundary above the conversation, where evidence that belongs to no single
  /// message — the current handoff, a typed reference attached to the
  /// destination — is drawn once (plan 08-conversation-cards task 1 step 10).
  static const String handoffBoundaryNodeId = 'handoff-boundary';

  @override
  State<Transcript> createState() => _TranscriptState();
}

/// How one conversation's prose links to the work it names.
@immutable
class TranscriptLinks {
  const TranscriptLinks({required this.mark, required this.open});

  /// The prose with what it names made links.
  final String Function(String text) mark;

  /// What following an address does, or null when it opens nothing here.
  final VoidCallback? Function(String href) open;
}

class _TranscriptState extends State<Transcript> {
  final _controller = TranscriptScrollController();

  /// A transcript longer than this is laid out from a row near its end, so
  /// opening it builds the rows it shows and not every row before them.
  static const _longList = 200;

  /// The rows from the origin to the end: more than the tallest window holds.
  static const _tailRows = _longList ~/ 2;

  /// The first row of the forward half, once the list has been split.
  int? _split;

  final _originKey = GlobalKey();

  /// Where the split falls among [items], or null for a list read from the
  /// top. Once split, a list stays split while it is on screen, so its offsets
  /// keep their meaning.
  int? _splitOf(List<ReadingEntry> items) {
    final view = widget.view;
    final origin = view.listOrigin;
    if (origin != null) {
      final at = items.indexWhere((item) => item.id == origin);
      if (at >= 0) return _split = at;
    }
    var split = _split;
    if (split == null) {
      if (origin == null && (!view.following || items.length <= _longList)) {
        return null;
      }
      split = items.length - _tailRows;
    }
    // The origin row has gone, as a finished step does when it folds.
    split = split.clamp(0, math.max(0, items.length - 1));
    view.listOrigin = items.isEmpty ? null : items[split].id;
    return _split = split;
  }

  final _listKey = GlobalKey(debugLabel: 'transcript');
  late final TranscriptSelection _selection =
      widget.selection ?? TranscriptSelection(textOf: widget.store.plainText);
  List<TranscriptRow> _rows = const [];
  List<ActivityGroup> _groups = const [];
  List<ReadingEntry> _entries = const [];

  /// The turn that was running at the last layout.
  String? _runningTurn;

  /// Whether a finished transcript was put at its answer rather than its end,
  /// so the next turn is followed again.
  bool _rested = false;

  /// Where that put the list; null until the move is made.
  double? _restedAt;

  FactoryStore? _factory;
  ({String host, String id})? _item;
  FactoryJob? _job;

  /// Whether the factory lists this session as one of its workers'.
  bool _workerSession = false;

  /// Where the person's choice of layout is kept, when there is such a place.
  GeneralPreferences? _preferences;

  /// The layout the rows were last worked out for.
  TranscriptLayout? _laidOut;

  /// What the agent is doing now, as the status line says it.
  TurnProgress? _progress;

  /// When the thing on the status line began, and whether it has been waited
  /// for a long time.
  final _progressClock = ProgressClock();

  /// Redraws the status line for the moment a wait becomes slow.
  Timer? _slowTimer;

  /// The entries the rows were last worked out from, and the store generation
  /// they were read at, so a row that is new tells an arrival from a redraw.
  Set<String> _lastEntryIds = const {};
  int _lastLayoutGeneration = -1;
  bool _laidOutOnce = false;

  /// The rows that arrived at the live end and are still rising in.
  final _arriving = <String>{};

  /// The messages that just arrived in the transcript, with the words that
  /// close under them, the ones settled in this pass, and the height each
  /// closed mark keeps so the prompt above it does not move.
  final _settling = <String, String>{};
  final _settledPass = <String>{};
  final _settledHeight = <String, double>{};

  /// The rows whose prompt the arrived message took the place of.
  bool _tookPending(ReadingEntry item) =>
      _settledPass.contains(item.id) || item.ids.any(_settledPass.contains);

  TranscriptKind get _kind =>
      _workerSession ? TranscriptKind.worker : widget.kind;

  bool get _bubbles => _presentation == TranscriptLayout.conversation;

  /// How a reference is followed, from the [LinkScope] above.
  void Function(Place place)? _open;

  /// The caller's links, or those [Transcript.home] and the factory make:
  /// pull request numbers and the Studio's own addresses (T15).
  TranscriptLinks? get _links {
    final given = widget.links;
    if (given != null) return given;
    final open = _open;
    if (open == null) return null;
    var home = widget.home;
    final item = _item;
    if ((home == null || home.project == '') && item != null) {
      final root = _factory?.byId(item.host, item.id)?.projectRoot ?? '';
      if (root.isNotEmpty) home = (host: item.host, project: root);
    }
    if (home == null || home.host.isEmpty || home.project == '') return null;
    final (:host, :project) = home;
    final factory = _factory;
    String? itemOf(int number) => factory == null
        ? null
        : itemOfPull(factory, host, number, project: project);
    return TranscriptLinks(
      mark: (text) => markPullNumbers(text, (n) => itemOf(n) != null),
      open: (href) {
        final place = placeOfReference(href, host: host, itemOf: itemOf);
        return place == null ? null : () => open(place);
      },
    );
  }

  final _depthOf = <String, int>{};
  final _rowContexts = <String, BuildContext>{};
  Density _lastDensity = Density.reading;

  String? _lastCursor;

  /// The node ids the transcript has already counted as seen, so an event
  /// appended while the person reads older content is counted once, and a
  /// patch that only edits a node the tree holds appends nothing (design.md
  /// D4).
  final _seen = <String>{};

  /// The store generation the seen nodes were read at: a new generation is a
  /// snapshot read again, never events the session appended.
  int _lastGeneration = 0;

  /// The list's own pixels at the last frame, so a movement of the list the
  /// person made is told from a relayout that moved the row they read.
  double _lastPixels = 0;
  bool _keeping = false;

  bool _holding = false;

  /// Whether the person last moved the list towards earlier rows. It outlasts
  /// the movement: a wheel and a trackpad come to rest after every step, and a
  /// step that ends near the live end is not a return to it. Moving back
  /// towards the end clears it.
  bool _movingEarlier = false;

  /// Whether a person is moving the list now: a finger is on it, or it is still
  /// gliding from one. Nothing else moves the list until it ends.
  bool get _held => _holding;

  bool _lastFindOpen = false;
  String _lastFindQuery = '';
  int _lastFindIndex = 0;
  int _lastFindStep = 0;

  /// The matches the find's query has, as they were last counted.
  List<String> _matchIds = const [];
  String _matchQuery = '';
  int _matchRev = -1;
  int _matchGeneration = -1;

  void _recompute() {
    _settledPass.clear();
    _settleOutgoing();
    _rows = flattenRows(widget.store, widget.view);
    _depthOf
      ..clear()
      ..addEntries([for (final row in _rows) MapEntry(row.id, row.depth)]);
    _groups = projectActivity(widget.store, [for (final row in _rows) row.id]);
    _takeProgress();
    _layout();
  }

  /// Feeds the progress clock what the agent is doing, and sets the timer for
  /// the moment a wait becomes slow.
  void _takeProgress() {
    _slowTimer?.cancel();
    _slowTimer = null;
    final at = widget.now ?? DateTime.now();
    final p = widget.progress;
    final wasThinking = _progress?.kind == ProgressKind.thinking;
    if (p == null) {
      _progress = null;
      if (wasThinking) widget.view.forgetOpen(liveThoughtKey);
      _progressClock.take(null, rev: widget.store.rev, at: at);
      return;
    }
    final next = turnProgress(
      widget.store,
      running: widget.running ?? false,
      outgoing: widget.view.outgoing,
      asking: widget.asks.isNotEmpty,
      connected: p.connected,
      external: p.external,
    );
    // The live thought ended: the next one starts folded.
    if (wasThinking && next?.kind != ProgressKind.thinking) {
      widget.view.forgetOpen(liveThoughtKey);
    }
    _progressClock.take(next, rev: widget.store.rev, at: at);
    _progress = next;
    final left = _progressClock.remainingToSlow(at);
    if (left != null && left > Duration.zero) {
      _slowTimer = Timer(left, () {
        if (mounted) setState(() {});
      });
    }
  }

  /// Tracks which rows are new since the last layout, and lets a row that is
  /// new at the live end rise in.
  void _trackArrivals(List<ReadingEntry> entries) {
    final ids = {for (final item in entries) item.id};
    final generation = widget.store.generation;
    final sameGeneration = _laidOutOnce && generation == _lastLayoutGeneration;
    final newIds = [
      for (final item in entries)
        if (!_lastEntryIds.contains(item.id) && !_tookPending(item)) item.id,
    ];
    _arriving.removeWhere((id) => !ids.contains(id));
    if (_laidOutOnce &&
        sameGeneration &&
        widget.view.following &&
        newIds.isNotEmpty &&
        newIds.length <= 3) {
      _arriving.addAll(newIds);
    }
    _lastEntryIds = ids;
    _lastLayoutGeneration = generation;
    _laidOutOnce = true;
  }

  /// A row has come to rest, so it is no longer arriving.
  void _arrived(String id) {
    if (_arriving.remove(id) && mounted) setState(() {});
  }

  /// The words the status line says, or null when there is nothing to say.
  String? get _statusWords {
    final current = _progress;
    if (widget.progress == null || current == null) return null;
    final at = widget.now ?? DateTime.now();
    return _progressClock.slowAt(at) ? slowModelWords : current.words;
  }

  /// The status line, last in the conversation, or null when the agent is
  /// waiting for the person or nothing runs.
  Widget? _statusLine() {
    final current = _progress;
    final words = _statusWords;
    if (widget.progress == null || current == null || words == null) {
      return null;
    }
    final at = widget.now ?? DateTime.now();
    final slow = _progressClock.slowAt(at);
    final tone = current.kind == ProgressKind.reconnecting
        ? StatusLineTone.off
        : slow
        ? StatusLineTone.quiet
        : StatusLineTone.busy;
    final thinking = current.kind == ProgressKind.thinking;
    return StatusLine(
      words,
      key: const ValueKey('status-line'),
      // A lost connection has no start to count from.
      since: current.kind == ProgressKind.reconnecting
          ? null
          : _progressClock.since,
      now: widget.now,
      tone: tone,
      thinking: thinking,
      detail: current.detail,
      child: thinking ? _liveThinkingPeek() : null,
    );
  }

  /// The latest lines of the thinking going on, under the status line's words.
  Widget? _liveThinkingPeek() {
    final text = widget.store.node(liveThinkingNodeId)?.thinking?.text ?? '';
    if (text.trim().isEmpty) return null;
    final open = widget.view.openChoice(liveThoughtKey) ?? false;
    return ThinkingPeek(
      text,
      open: open,
      onToggle: () => _disclose(liveThoughtKey, !open),
    );
  }

  /// Who reads a message added to running work.
  String get _agentName => widget.progress?.agentName ?? 'The agent';

  /// The rows the view draws. A turn that has just finished keeps the layout
  /// it ran with when the person is not following the live end, or opened one
  /// of its steps: nothing moves until they leave the thread.
  void _layout() {
    final view = widget.view;
    _laidOut = _presentation;
    if (view.density == Density.full) {
      _runningTurn = null;
      String turn = '';
      final turnOf = <String, String>{};
      for (final root in widget.store.roots) {
        turn = root;
        final stack = [root];
        while (stack.isNotEmpty) {
          final id = stack.removeLast();
          turnOf[id] = turn;
          stack.addAll(widget.store.node(id)?.children ?? const <String>[]);
        }
      }
      _entries = [
        for (final row in _rows)
          ReadingEntry(
            kind: ReadingKind.node,
            id: row.id,
            ids: [row.id],
            turnId: turnOf[row.id] ?? row.id,
            depth: widget.flush ? 0 : row.depth,
            firstTurn: turnOf[row.id] == widget.store.roots.firstOrNull,
            lastTurn: turnOf[row.id] == widget.store.roots.lastOrNull,
          ),
      ];
      _trackArrivals(_entries);
      _pruneSettled(_entries);
      return;
    }
    // The running call is named below by the status line, so its row is left
    // out; nothing is drawn twice. A question or a lost connection does not
    // name the call, so the row stays.
    final runningBelow = _namesRunningCall || _namesThinking;
    var layout = readingLayout(
      widget.store,
      view,
      running: widget.running,
      waiting: widget.asks.isNotEmpty,
      inline: !_bubbles,
      answerFirst: _bubbles,
      runningBelow: runningBelow,
    );
    final before = _runningTurn;
    if (before != null &&
        layout.runningTurn != before &&
        !view.held(before) &&
        (!view.following || _openedStepIn(before))) {
      view.hold(before);
      layout = readingLayout(
        widget.store,
        view,
        running: widget.running,
        waiting: widget.asks.isNotEmpty,
        inline: !_bubbles,
        answerFirst: _bubbles,
        runningBelow: runningBelow,
      );
    }
    _runningTurn = layout.runningTurn;
    _entries = layout.entries;
    _trackArrivals(_entries);
    _pruneSettled(_entries);
  }

  bool _openedStepIn(String turnId) =>
      (widget.store.node(turnId)?.children ?? const <String>[]).any(
        (id) => widget.view.openChoice(stepKey(id)) ?? false,
      );

  /// Opens or folds one disclosure. Opening is reading, so the list stops
  /// following the live end first and nothing moves under the person.
  void _disclose(String key, bool open) {
    if (open) widget.view.following = false;
    widget.view.setOpen(key, open);
  }

  /// The work item of the worker whose transcript this is, when the factory
  /// holds one: held open while the transcript is, and read again as the
  /// factory moves.
  void _readJob() {
    final factory = _factory;
    // A subagent's store carries its parent's session, so a worker's children
    // are a worker's too.
    _workerSession =
        widget.job != null ||
        factory != null &&
            factoryItemOfWorker(factory, widget.store.sessionId) != null;
    if (widget.job != null || factory == null || widget.store.subagentId != 0) {
      _job = widget.job;
      return;
    }
    var item = _item;
    if (item == null) {
      item = factoryItemOfWorker(factory, widget.store.sessionId);
      if (item == null) return;
      _item = item;
      final found = item;
      // Opening reads the item, which tells listeners: never during a build.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _item == found) {
          _opened = true;
          factory.open(found.host, found.id);
        }
      });
    }
    final record = factory.byId(item.host, item.id);
    _job = record == null
        ? null
        : factoryJobOf(record, item.host, widget.store.sessionId);
  }

  bool _opened = false;

  void _onFactory() {
    final before = _job;
    _readJob();
    final moved = _presentation != _laidOut;
    if (moved) _recompute();
    // A read can also name a pull request the answer mentions.
    if (!moved && before == null && _job == null && _open == null) return;
    if (mounted) setState(() {});
  }

  void _releaseItem() {
    final item = _item;
    final factory = _factory;
    if (item != null && factory != null && _opened) {
      factory.close(item.host, item.id);
    }
    _item = null;
    _opened = false;
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final scope = LinkScope.maybeOf(context);
    _open = scope?.open;
    final factory =
        widget.factory ??
        scope?.factory ??
        context
            .dependOnInheritedWidgetOfExactType<StudioScope>()
            ?.services
            .factory
            .factory;
    if (factory != _factory) {
      _factory?.removeListener(_onFactory);
      _releaseItem();
      _factory = factory;
      factory?.addListener(_onFactory);
    }
    final preferences =
        widget.preferences ??
        context
            .dependOnInheritedWidgetOfExactType<StudioScope>()
            ?.services
            .preferences
            .general;
    if (preferences != _preferences) {
      _preferences?.removeListener(_onLayoutChoice);
      _preferences = preferences;
      preferences?.addListener(_onLayoutChoice);
    }
    _readJob();
    if (_presentation != _laidOut) _recompute();
  }

  /// The person chose a layout, here or in another transcript of this kind.
  void _onLayoutChoice() {
    if (_presentation == _laidOut || !mounted) return;
    setState(_recompute);
    if (widget.view.following) _followSoon();
  }

  /// The list's own box: the viewport a row's offset is measured from.
  RenderBox? get _listBox {
    final box = _listKey.currentContext?.findRenderObject();
    return box is RenderBox && box.hasSize ? box : null;
  }

  /// The node ids the store holds now, taken as already seen: the baseline a
  /// snapshot read again is counted from, so replaying the tree never counts
  /// its nodes as newly appended.
  void _countSeen() {
    _seen
      ..clear()
      ..addAll([for (final node in widget.store.nodes) node.id]);
  }

  /// Counts the nodes the store appended while the person was detached from
  /// the live end, once each: a patch that only edits a node the tree
  /// already holds appends nothing, and a node counted before is never
  /// counted again (design.md D4).
  void _countAppended() {
    var added = 0;
    for (final node in widget.store.nodes) {
      if (!_seen.add(node.id)) continue;
      if (node.kind == 'band') continue;
      added++;
    }
    if (added > 0) widget.view.rememberUnseen(widget.view.unseen + added);
  }

  /// Where the transcript's top edge sits on its rows: the source node that
  /// holds the top edge and how far its top sits below the viewport's top. A
  /// row outside the built window holds no box, so the top edge's own row is
  /// what this reads.
  TranscriptAnchor? _captureAnchor() {
    final list = _listBox;
    if (list == null) return null;
    TranscriptAnchor? above;
    TranscriptAnchor? below;
    for (final entry in _rowContexts.entries) {
      final box = entry.value.findRenderObject();
      if (box is! RenderBox || !box.hasSize) continue;
      final offset = box.localToGlobal(Offset.zero, ancestor: list).dy;
      if (offset <= 0.5) {
        if (above == null || offset > above.offset) {
          above = TranscriptAnchor(entry.key, offset);
        }
      } else if (below == null || offset < below.offset) {
        below = TranscriptAnchor(entry.key, offset);
      }
    }
    return above ?? below;
  }

  /// Schedules the reading place to be kept after the frame that is being
  /// built: a wider or narrower column (the dock resizing), an activity group
  /// opening and a patch that rewrapped a row all move the row a person was
  /// reading without moving the list.
  void _keepAnchorSoon() {
    if (_keeping) return;
    _keeping = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _keeping = false;
      _keepAnchor();
    });
  }

  /// Keeps the reading place: the row at the top edge and the pixel offset it
  /// sits at. A movement of the list the person made is the list's own — the
  /// place is then whatever is at the top edge — and a relayout that moved
  /// the row while the list stayed put is corrected by scrolling by the
  /// difference, so the person keeps what they were reading (design.md D4).
  void _keepAnchor() {
    if (!mounted || !_controller.hasClients) return;
    if (_held) return;
    final position = _controller.position;
    final pixels = position.pixels;
    final moved = (pixels - _lastPixels).abs() > 0.5;
    _lastPixels = pixels;
    if (widget.view.following) {
      widget.view.rememberAnchor(_captureAnchor());
      return;
    }
    if (moved) {
      // The list moved the way the person scrolled it: the place is the row at
      // the top edge now, never the one they had before scrolling — keeping
      // that one would pull the next relayout back to where they were.
      widget.view.rememberAnchor(_captureAnchor());
      return;
    }
    final list = _listBox;
    if (list == null) return;
    final was = widget.view.anchor;
    if (was != null) {
      final box = _rowContexts[was.nodeId]?.findRenderObject();
      if (box is RenderBox && box.hasSize) {
        final offset = box.localToGlobal(Offset.zero, ancestor: list).dy;
        final delta = offset - was.offset;
        if (delta.abs() > 0.5) {
          final target = (pixels + delta).clamp(
            position.minScrollExtent,
            position.maxScrollExtent,
          );
          if ((target - pixels).abs() > 0.5) _controller.jumpTo(target);
          _lastPixels = _controller.position.pixels;
        }
        return;
      }
      // The anchor's row is gone from the built window — a patch removed it
      // — or it sits far outside it: the place is the rows that are built,
      // and the list is never moved to a row it cannot find.
    }
    widget.view.rememberAnchor(_captureAnchor());
  }

  /// The matches the find's query has, counted only when the query or the
  /// store's revision changed: a rebuild that changed neither reads the
  /// matches it already counted, so a clock tick costs no search.
  List<String> _matches() {
    final query = widget.view.findQuery;
    if (query.trim().isEmpty) {
      _matchQuery = query;
      _matchIds = const [];
      _matchRev = widget.store.rev;
      _matchGeneration = widget.store.generation;
      widget.view.rememberFindMatches(0);
      return _matchIds;
    }
    if (query == _matchQuery &&
        widget.store.rev == _matchRev &&
        widget.store.generation == _matchGeneration) {
      return _matchIds;
    }
    _matchQuery = query;
    _matchRev = widget.store.rev;
    _matchGeneration = widget.store.generation;
    _matchIds = transcriptMatches(widget.store, query);
    widget.view.rememberFindMatches(_matchIds.length);
    return _matchIds;
  }

  /// Reveals the match the find is on, after a frame that moved to it: the
  /// match's folded ancestors unfold, its activity group opens and its row is
  /// scrolled to. Typing a query reveals nothing — searching never steals
  /// the scroll (design.md D4) — and only the person's own move does.
  void _revealMatchSoon() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final matches = _matchIds;
      final index = widget.view.findIndex;
      if (matches.isEmpty || index < 0 || index >= matches.length) return;
      final id = matches[index];
      revealNode(widget.store, widget.view, id);
      widget.view.cursor = id;
      _revealNodeSoon(id);
    });
  }

  ActivityGroup? _groupOf(String id) {
    for (final group in _groups) {
      if (group.ids.contains(id)) return group;
    }
    return null;
  }

  @override
  void initState() {
    super.initState();
    if (widget.view.following) widget.view.listOrigin = null;
    widget.store.addListener(_onStore);
    widget.view.addListener(_onView);
    widget.view.outgoingDrawn++;
    _controller.addListener(_onScroll);
    _lastDensity = widget.view.density;
    _lastCursor = widget.view.cursor;
    _lastFindOpen = widget.view.findOpen;
    _lastFindQuery = widget.view.findQuery;
    _lastFindIndex = widget.view.findIndex;
    _lastFindStep = widget.view.findStep;
    _lastGeneration = widget.store.generation;
    _lastRoots = widget.store.roots.length;
    _countSeen();
    _recompute();
    final cursor = widget.view.cursor;
    if (cursor != null) {
      final group = _groupOf(cursor);
      if (group != null &&
          group.kind != ActivityKind.diagnostics &&
          (group.isGrouped || group.count > 1)) {
        widget.view.revealGroup(group.firstId);
      }
      if (widget.view.density == Density.reading) {
        revealReading(widget.store, widget.view, cursor);
        _recompute();
      }
    }
    if (widget.empty != null) {
      // A reason standing in place of the rows is read at the top, whatever
      // the thread is doing: it must not be scrolled out above a tall tail.
      _restSoon();
    } else if (widget.running == false &&
        widget.view.following &&
        widget.view.scrollOffset == null &&
        widget.view.anchor == null &&
        widget.view.cursor == null) {
      _restSoon();
    } else if (widget.view.following) {
      _followSoon();
    } else {
      final anchor = widget.view.anchor;
      if (anchor != null) {
        _restoreAnchorSoon(anchor);
      } else {
        final offset = widget.view.scrollOffset;
        if (offset != null) _restoreSoon(offset);
      }
    }
  }

  @override
  void didUpdateWidget(Transcript old) {
    super.didUpdateWidget(old);
    if (old.store != widget.store) {
      old.store.removeListener(_onStore);
      widget.store.addListener(_onStore);
      // Another transcript is another list: no drag from the old one holds it.
      _holding = false;
      _movingEarlier = false;
      // Another transcript — a child switched, or another session's — is
      // another tree: its nodes are what it holds now, never events this one
      // appended, so nothing is counted as unseen across the switch.
      _lastGeneration = widget.store.generation;
      _countSeen();
      _matchRev = -1;
      _recompute();
    }
    if (old.view != widget.view) {
      old.view.removeListener(_onView);
      widget.view.addListener(_onView);
      old.view.outgoingDrawn--;
      widget.view.outgoingDrawn++;
      _recompute();
    }
    if (old.kind != widget.kind) _recompute();
    if (old.progress != widget.progress) _recompute();
    if (old.running != widget.running) {
      _recompute();
      if (widget.running == true && _rested) {
        _rested = false;
        widget.view.following = true;
      }
    }
    // A waiting turn's layout follows the asks, which come from another model
    // than the thread's running flag: a question arriving must reopen the
    // last step even when the thread already reads as not running.
    if (!listEquals(old.asks, widget.asks)) _recompute();
    if (old.job != widget.job || old.store != widget.store) {
      if (old.store != widget.store) _releaseItem();
      _readJob();
    }
    // What a caller draws after a turn arrives without a row of its own, so a
    // person at the live end is kept there. A reason standing in place of the
    // rows instead rests at the top, where it can be read above the tail.
    if (widget.empty != null) {
      if (old.empty == null) _restSoon();
    } else if (widget.view.following &&
        (widget.turnFooter != null || widget.tail != null)) {
      _followSoon();
    }
  }

  @override
  void dispose() {
    _holding = false;
    _movingEarlier = false;
    _slowTimer?.cancel();
    _factory?.removeListener(_onFactory);
    _preferences?.removeListener(_onLayoutChoice);
    _releaseItem();
    // The person has left the thread: what was held may fold.
    widget.view.releaseHeld();
    widget.store.removeListener(_onStore);
    widget.view.removeListener(_onView);
    widget.view.outgoingDrawn--;
    _controller.dispose();
    if (widget.selection == null) _selection.dispose();
    super.dispose();
  }

  int _lastRoots = 0;

  void _onStore() {
    final before = _rows.length;
    final drawn = _entries.length;
    final roots = _lastRoots;
    _lastRoots = widget.store.roots.length;
    // A snapshot the bridge read again is a whole tree, not events the
    // session appended, so it is counted as seen and never as new
    // (design.md D4).
    final generation = widget.store.generation;
    final replay = generation != _lastGeneration;
    _lastGeneration = generation;
    _recompute();
    _readJob();
    final grew = _rows.length != before || _entries.length != drawn;
    // A new turn is the person's own next message: it is followed again. So
    // is the first tree to arrive after an empty state (a failed open that
    // was retried): its list rested at the top awaiting it.
    if (_rested &&
        (!replay || roots == 0) &&
        widget.store.roots.length > roots) {
      _rested = false;
      _restedAt = null;
      widget.view.following = true;
    }
    setState(() {});
    if (widget.view.following) {
      _countSeen();
      if (grew) _followSoon();
      return;
    }
    if (replay) {
      _countSeen();
    } else {
      _countAppended();
    }
  }

  /// How far the daemon's clock may run behind this device's.
  static const _clockSlack = Duration(seconds: 30);

  /// Takes away the messages sent from here that the transcript now holds.
  /// A message is one that has arrived only if the transcript did not hold it
  /// when the send was made, and no two sends take the same one.
  void _settleOutgoing() {
    final view = widget.view;
    final pending = view.outgoing;
    if (pending.isEmpty) return;
    if (widget.store.status != StackStatus.ready) {
      for (final out in pending) {
        if (out.seen == null) out.unread = true;
      }
      return;
    }
    final said = [
      for (final node in widget.store.nodes)
        if (node.kind == 'message' && node.message?.role == 'user') node,
    ]..sort((a, b) => (a.message!.at ?? 0).compareTo(b.message!.at ?? 0));
    final arrived = <Outgoing>{};
    final matched = <String, Outgoing>{};
    for (final out in pending) {
      // The first look is in the frame the message was sent. Where nothing
      // had been read by then, only what is clearly older is ruled out.
      final before = out.at.subtract(_clockSlack).millisecondsSinceEpoch;
      final seen = out.seen ??= {
        for (final node in said)
          if (!out.unread || (node.message!.at ?? 0) < before) node.id,
      };
      if (!out.mayArrive) continue;
      final words = out.text.trim();
      final node = said.where((node) {
        if (seen.contains(node.id)) return false;
        final content = node.message!.content.trim();
        return content == words ||
            content.startsWith('$words\n') ||
            // A turn stopped before it took a steer records it in the note.
            content.startsWith('[turn interrupted]') && content.contains(words);
      }).firstOrNull;
      if (node == null) continue;
      arrived.add(out);
      matched[node.id] = out;
      for (final other in pending) {
        other.seen?.add(node.id);
      }
    }
    for (final entry in matched.entries) {
      _settingOf(entry.key, entry.value.steer ? 'Read' : 'Sent');
      _settledPass.add(entry.key);
    }
    if (arrived.isNotEmpty) view.outgoingArrived(arrived);
  }

  /// Under the prompt of a message that just arrived, the words close at once:
  /// "Sent", or "Read" for a steer.
  void _settingOf(String nodeId, String words) {
    _settling.putIfAbsent(nodeId, () => words);
  }

  /// The words under an arrived message have closed: the text is forgotten
  /// and the height it held is kept, so the prompt over it does not move.
  void _forgetSettled(String nodeId, double height) {
    if (_settling.remove(nodeId) == null) return;
    _settledHeight[nodeId] = height;
    if (mounted) setState(() {});
  }

  /// Drops the kept heights of rows the transcript no longer draws.
  void _pruneSettled(List<ReadingEntry> entries) {
    final live = {for (final entry in entries) entry.id};
    _settledHeight.removeWhere((id, _) => !live.contains(id));
  }

  /// The messages sent from here that the transcript does not hold yet, drawn
  /// as they will be once it does.
  ///
  /// Then the messages the band says the agent has not read yet that this
  /// page is not already drawing: one sent from another page, or one kept
  /// through a restart. One outgoing message hides one waiting text, so two
  /// equal messages are drawn twice.
  List<Widget> _pending() => [
    for (final out in widget.view.outgoing)
      if (!(out.failed && out.text == widget.unsentText))
        Arrive(
          key: ObjectKey(out),
          rise: Space.s24,
          child: PendingMessage(
            bubble: _bubbles,
            message: _pendingWords(out),
            failed: out.failed,
            status: switch (out.state) {
              OutgoingState.failed => out.why,
              OutgoingState.queued =>
                'Queued until the daemon finishes updating',
              OutgoingState.sending =>
                out.steer && widget.running == false
                    ? 'Waiting to be taken up'
                    : 'Sending',
              OutgoingState.sent =>
                out.steer
                    ? (widget.running == false
                          ? 'Waiting to be taken up'
                          : '$_agentName will read this after the current step')
                    : 'Sent',
            },
            tick: out.state == OutgoingState.sent && !out.steer,
            actions: [if (out.failed) _failedActions(out)],
          ),
        ),
    for (final (index, text) in _waitingAlone.indexed)
      Arrive(
        key: ValueKey('waiting/$index/$text'),
        rise: Space.s24,
        child: PendingMessage(
          bubble: _bubbles,
          message: TurnPrompt(
            text: text,
            speaker: _bubbles ? null : 'You',
            note: _bubbles ? 'You steered' : null,
          ),
          status: _sessionIdle
              ? 'Read with your next message'
              : '$_agentName will read this after the current step',
        ),
      ),
  ];

  /// Whether no turn is running: a caller that passed no running flag leaves
  /// it to the tree's own live nodes, so a stopped turn reads as idle.
  bool get _sessionIdle =>
      widget.running == false ||
      (widget.running == null &&
          !widget.store.nodes.any(
            (node) => (node.live ?? false) || node.tool?.running != null,
          ));

  /// The waiting messages no message sent from this page already shows.
  List<String> get _waitingAlone {
    final waiting = widget.store.waiting;
    if (waiting.isEmpty) return const [];
    final shown = <String, int>{};
    for (final out in widget.view.outgoing) {
      if (out.failed && out.text == widget.unsentText) continue;
      final key = out.text.trim();
      shown[key] = (shown[key] ?? 0) + 1;
    }
    final alone = <String>[];
    for (final text in waiting) {
      final key = text.trim();
      final left = shown[key] ?? 0;
      if (left > 0) {
        shown[key] = left - 1;
        continue;
      }
      alone.add(text);
    }
    return alone;
  }

  /// What can be done about a failed message. It is sent again from here
  /// only once the field no longer holds it: until then Send does that.
  Widget _failedActions(Outgoing out) => ListenableBuilder(
    listenable: widget.view,
    builder: (context, _) {
      final again = out.again;
      return Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (again != null && widget.view.draft.trim() != out.line.trim()) ...[
            Btn('Send again', onTap: () => unawaited(again())),
            const SizedBox(width: Space.s8),
          ],
          Btn('Dismiss', onTap: () => widget.view.removeOutgoing(out)),
        ],
      );
    },
  );

  Widget _pendingWords(Outgoing out) {
    final speaker = _bubbles
        ? null
        : out.steer
        ? 'You steered'
        : _kind == TranscriptKind.worker
        ? 'Task'
        : 'You';
    if (!_bubbles && !out.steer && isLongPrompt(out.text)) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          TranscriptSpeaker(speaker!, at: out.at),
          TaskCard(
            excerpt: firstParagraph(out.text),
            body: out.text,
            open: false,
            onToggle: () {},
          ),
        ],
      );
    }
    return TurnPrompt(
      text: out.text,
      speaker: speaker,
      note: out.steer && _bubbles ? 'You steered' : null,
      at: out.at,
    );
  }

  /// How many messages were on their way when the view was last looked at.
  int _lastOutgoing = 0;

  /// The stopped turn whose request was sent again from here and is still on
  /// its way: its button reads Sending… and takes no second press until the
  /// transcript moves on to a newer turn or an outgoing message fails.
  String? _sendingAgain;

  void _runAgain(String turnId, String text) {
    if (_sendingAgain == turnId) return;
    setState(() => _sendingAgain = turnId);
    widget.onRunAgain?.call(text);
  }

  /// The view's [ThreadViewState.readingRevision] as it was last drawn.
  int _lastReading = -1;

  void _onView() {
    // Typing changes the draft and nothing a transcript draws.
    if (widget.view.readingRevision == _lastReading) return;
    _lastReading = widget.view.readingRevision;
    // A message that failed to send puts the stopped turn's button back.
    if (_sendingAgain != null &&
        widget.view.outgoing.any((out) => out.failed)) {
      _sendingAgain = null;
    }
    // A message just sent — from here, or by another page and waiting — is
    // what the person is looking for.
    final sent = widget.view.outgoing.length + widget.store.waiting.length;
    final added = sent > _lastOutgoing;
    _lastOutgoing = sent;
    if (added) {
      _rested = false;
      _restedAt = null;
      widget.view.following = true;
    }
    final density = widget.view.density;
    final cursor = widget.view.cursor;
    final modeChanged = density != _lastDensity;
    final cursorChanged = cursor != _lastCursor;
    _lastDensity = density;
    _lastCursor = cursor;
    final findOpen = widget.view.findOpen;
    final findQuery = widget.view.findQuery;
    final findIndex = widget.view.findIndex;
    final findStep = widget.view.findStep;
    // A move to a match is the person's own: typing a query counts its
    // matches and moves nothing, so searching never steals the scroll
    // (design.md D4). A new query is no move either, whatever place it
    // resets the match to.
    final findMoved =
        findQuery == _lastFindQuery &&
        (findIndex != _lastFindIndex || findStep != _lastFindStep);
    final cancelledFind = !findOpen && _lastFindOpen;
    _lastFindOpen = findOpen;
    _lastFindQuery = findQuery;
    _lastFindIndex = findIndex;
    _lastFindStep = findStep;
    _recompute();
    if ((modeChanged || cursorChanged) &&
        cursor != null &&
        widget.view.density == Density.reading) {
      revealReading(widget.store, widget.view, cursor);
      _recompute();
    }
    if ((modeChanged || cursorChanged) && cursor != null) {
      final group = _groupOf(cursor);
      if (group != null &&
          group.kind != ActivityKind.diagnostics &&
          (group.isGrouped || group.count > 1)) {
        widget.view.revealGroup(group.firstId);
      }
    }
    setState(() {});
    if (widget.view.following) _followSoon();
    if (cancelledFind) {
      // Cancelling the find puts the reading place back where it was before
      // the search opened (design.md D4).
      final anchor = widget.view.findAnchor;
      if (anchor != null && !widget.view.following) {
        _restoreAnchorSoon(anchor);
      }
    }
    if (modeChanged || cursorChanged) _revealSoon();
    if (findMoved && findOpen) _revealMatchSoon();
  }

  /// Brings the unbuilt row at [index] near the window. A list read from the
  /// top is taken to where the row stands among the rows; a split one is laid
  /// out from the row itself, which needs no guess and builds nothing between.
  void _bringNear(List<ReadingEntry> items, int index) {
    final position = _controller.position;
    if (_split != null) {
      final origin = math.min(index, math.max(0, items.length - _tailRows));
      setState(() {
        widget.view.listOrigin = items[origin].id;
        _split = origin;
      });
      _controller.jumpTo(0);
      return;
    }
    final target =
        position.minScrollExtent +
        (position.maxScrollExtent - position.minScrollExtent) *
            index /
            (items.length - 1);
    _controller.jumpTo(
      target.clamp(position.minScrollExtent, position.maxScrollExtent),
    );
  }

  /// Keeps the selected node visible after a mode change or a cursor move,
  /// scrolled to its built row, or to the nearest position when its group is
  /// too far away to be built yet.
  void _revealSoon() {
    final cursor = widget.view.cursor;
    if (cursor == null) return;
    _revealNodeSoon(cursor);
  }

  /// Keeps [nodeId] visible after a mode change, a cursor move or a find that
  /// moved to a match: scrolled to its built row, or to the nearest position
  /// when its group is too far away to be built yet.
  void _revealNodeSoon(String nodeId) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final group = _groupOf(nodeId);
      final context =
          _rowContexts[nodeId] ?? _rowContexts[group?.firstId ?? nodeId];
      if (context != null && context.mounted) {
        unawaited(Scrollable.ensureVisible(context, alignment: 0.5));
        return;
      }
      final items = _entries;
      final index = items.indexWhere(
        (item) => item.id == nodeId || item.ids.contains(nodeId),
      );
      if (index < 0 || !_controller.hasClients) return;
      final position = _controller.position;
      if (!position.hasContentDimensions ||
          position.maxScrollExtent <= position.minScrollExtent) {
        return;
      }
      if (items.length < 2) return;
      _bringNear(items, index);
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        final context = _rowContexts[nodeId];
        if (context != null && context.mounted) {
          unawaited(Scrollable.ensureVisible(context, alignment: 0.5));
        }
      });
    });
  }

  /// Puts the transcript's top edge back on [anchor]: the row it names
  /// scrolls to the offset it had, and a row the list cannot find leaves
  /// the list where it is rather than jumping to nowhere. A person following
  /// the live end is not moved back.
  ///
  /// The row may sit outside the built window — a search that revealed a match
  /// far up the list leaves the place the search opened at not drawn — so the
  /// list is first taken to where the row stands among the rows its mode
  /// draws, and once the row is drawn the place is corrected to its offset.
  void _restoreAnchorSoon(TranscriptAnchor anchor) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || widget.view.following) return;
      if (!_controller.hasClients) return;
      final position = _controller.position;
      if (!position.hasContentDimensions) return;
      final list = _listBox;
      if (list == null) return;
      final box = _rowContexts[anchor.nodeId]?.findRenderObject();
      if (box is! RenderBox || !box.hasSize) {
        final items = _entries;
        final index = items.indexWhere(
          (item) =>
              item.id == anchor.nodeId || item.ids.contains(anchor.nodeId),
        );
        if (index < 0 || items.length < 2) return;
        if (position.maxScrollExtent <= position.minScrollExtent) return;
        _bringNear(items, index);
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted || widget.view.following) return;
          if (!_controller.hasClients) return;
          final position = _controller.position;
          final list = _listBox;
          if (list == null) return;
          final box = _rowContexts[anchor.nodeId]?.findRenderObject();
          if (box is! RenderBox || !box.hasSize) return;
          final offset = box.localToGlobal(Offset.zero, ancestor: list).dy;
          final target = (position.pixels + (offset - anchor.offset)).clamp(
            position.minScrollExtent,
            position.maxScrollExtent,
          );
          if ((target - position.pixels).abs() > 0.5) {
            _controller.jumpTo(target);
          }
        });
        return;
      }
      final offset = box.localToGlobal(Offset.zero, ancestor: list).dy;
      final target = (position.pixels + (offset - anchor.offset)).clamp(
        position.minScrollExtent,
        position.maxScrollExtent,
      );
      if ((target - position.pixels).abs() > 0.5) _controller.jumpTo(target);
    });
  }

  /// Puts a finished transcript at its answer rather than its end: the whole
  /// of a single turn from the top, else the last turn's prompt at the top
  /// edge, when the end would leave it above the window.
  void _restSoon() {
    if (widget.restAtTail) {
      _followSoon();
      return;
    }
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !_controller.hasClients) return;
      final position = _controller.position;
      if (position.maxScrollExtent <= position.minScrollExtent) {
        // A reason over a list too short to scroll still rests at the top, so
        // it stays in view when what follows it grows.
        if (widget.empty != null) {
          widget.view.following = false;
          _rested = true;
          _restedAt = 0;
          setState(() {});
        }
        return;
      }
      if (widget.store.roots.length <= 1) {
        _controller.jumpTo(position.minScrollExtent);
        widget.view.following = false;
        _rested = true;
        _restedAt = 0;
        setState(() {});
        return;
      }
      _controller.jumpTo(position.maxScrollExtent);
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted || !_controller.hasClients) return;
        final turn = widget.store.roots.last;
        final list = _listBox;
        if (list == null) return;
        for (final item in _entries.where((item) => item.turnId == turn)) {
          final context = _rowContexts[item.id];
          if (context == null || !context.mounted) continue;
          final box = context.findRenderObject();
          if (box is! RenderBox || !box.hasSize) return;
          if (box.localToGlobal(Offset.zero, ancestor: list).dy >= 0) return;
          unawaited(Scrollable.ensureVisible(context));
          widget.view.following = false;
          _rested = true;
          _restedAt = _controller.position.pixels;
          setState(() {});
          return;
        }
      });
    });
  }

  /// Takes the view to the end after the frame that made it longer.
  /// A list of unlike rows only estimates its end until it has built them, so
  /// the move is made again, a few frames at most, while the end moves away.
  void _followSoon([int tries = 4]) {
    if (_held) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !_controller.hasClients) return;
      if (_held) return;
      if (tries < 4 && !widget.view.following) return;
      final position = _controller.position;
      if (tries < 4 && position.pixels >= position.maxScrollExtent) return;
      _controller.jumpTo(position.maxScrollExtent);
      if (tries > 0) _followSoon(tries - 1);
    });
  }

  /// Takes the list back to where the person left it, once the first layout
  /// knows the extent the remembered offset is clamped to (D3: Back restores
  /// selection, drafts, focus and scroll). A person already following the live
  /// end is not moved back.
  void _restoreSoon(double offset) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || widget.view.following) return;
      if (!_controller.hasClients) return;
      final position = _controller.position;
      if (!position.hasContentDimensions) return;
      _controller.jumpTo(
        offset.clamp(position.minScrollExtent, position.maxScrollExtent),
      );
    });
  }

  /// The distance from the end within which the view still counts as at it.
  static const _endSlop = Sizes.touch;

  bool _atEnd(ScrollPosition position) =>
      !position.hasContentDimensions ||
      position.maxScrollExtent - position.pixels <= _endSlop;

  /// Whether the person moved away from the live end and has not come back,
  /// however short the way.
  bool _leftEnd(ScrollPosition position) =>
      _movingEarlier && position.maxScrollExtent - position.pixels > 0.5;

  /// A mouse's wheel glides from notch to notch. A trackpad is followed exactly,
  /// and so is a small step from a mouse: some browsers report a trackpad as
  /// one, and a fine wheel needs no help.
  void _onSignal(PointerSignalEvent event) {
    if (event is! PointerScrollEvent) return;
    final notch =
        event.kind == PointerDeviceKind.mouse &&
        event.scrollDelta.dy.abs() >= Sizes.touch;
    _controller.glide = notch ? Motion.of(context, Motion.base) : Duration.zero;
  }

  void _onScroll() {
    if (!_controller.hasClients) return;
    final position = _controller.position;
    final atEnd = _atEnd(position);
    // The place remembers where it was scrolled to even while following: a
    // person who then opens a child and comes Back returns to the same place
    // rather than the top.
    widget.view.rememberScroll(position.pixels);
    final restedAt = _restedAt;
    if (atEnd ||
        restedAt != null && (position.pixels - restedAt).abs() > Sizes.touch) {
      final was = _rested;
      _rested = false;
      _restedAt = null;
      if (was) setState(() {});
    }
    if (_held) return;
    if (atEnd) {
      // Moving towards earlier rows is not following, even while the list
      // still sits within the end's slop.
      if (_leftEnd(position)) return;
      if (widget.view.following) return;
      widget.view.following = true;
      // Returning to the live end is reading the live end: nothing the
      // session appended there is unseen.
      widget.view.clearUnseen();
      return;
    }
    if (widget.view.following) widget.view.following = false;
  }

  /// A ScrollNotification from the transcript's own list, at depth 0. A drag
  /// holds the list from start to the end of its glide; a move towards earlier
  /// rows stops following at once, and coming to rest at the end resumes it.
  bool _onScrollNotification(ScrollNotification notification) {
    if (notification.depth != 0) return false;
    if (notification is ScrollStartNotification &&
        notification.dragDetails != null) {
      _holding = true;
    } else if (notification is UserScrollNotification) {
      switch (notification.direction) {
        case ScrollDirection.forward:
          _movingEarlier = true;
          widget.view.following = false;
        case ScrollDirection.reverse:
          _movingEarlier = false;
        case ScrollDirection.idle:
          if (!_held) _settleAtEnd();
      }
    } else if (notification is ScrollEndNotification) {
      if (_held) _endHold();
    }
    return false;
  }

  /// The hold is over: follow when the list rests at the end, and otherwise
  /// take the reading place anew so an old anchor does not pull it back.
  void _endHold() {
    _holding = false;
    if (!mounted || !_controller.hasClients) return;
    final position = _controller.position;
    if (_atEnd(position) && !_leftEnd(position)) {
      _lastPixels = position.pixels;
      widget.view.following = true;
      widget.view.clearUnseen();
      _followSoon();
    } else {
      widget.view.following = false;
      // The rows' boxes are the previous frame's until this frame lays out,
      // so the reading place is taken after it.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted || _held || !_controller.hasClients) return;
        if (widget.view.following) return;
        _lastPixels = _controller.position.pixels;
        widget.view.rememberAnchor(_captureAnchor());
      });
    }
  }

  /// Coming to rest outside a drag: follow again when it is at the end.
  void _settleAtEnd() {
    if (!mounted || !_controller.hasClients) return;
    final position = _controller.position;
    if (!_atEnd(position) || _leftEnd(position)) return;
    if (widget.view.following) return;
    widget.view.following = true;
    widget.view.clearUnseen();
  }

  /// The asks pinned after one row: those whose step is this row, and — after
  /// the last row — those whose request named no step, or a step this tree
  /// does not hold (a folded or pruned row cannot strand a pending ask).
  List<model.Ask> _asksFor(ReadingEntry item, bool last) {
    final now = widget.now ?? DateTime.now();
    final held = <String>{};
    for (final row in _entries) {
      // The thoughts line lists the step ids its thoughts came from, but a
      // step that draws no row of its own (one with only thoughts) must not
      // count as held: its ask would be pinned to no row at all.
      if (row.kind == ReadingKind.thoughts) continue;
      for (final id in row.ids) {
        final at = id.lastIndexOf('step:');
        if (at >= 0) held.add(id.substring(at + 'step:'.length));
      }
    }
    // The thoughts line shares its source steps' ids, but it is not the row
    // for a step: the ask stays on the step's own row, once.
    bool holds(String step) =>
        item.id.endsWith('step:$step') ||
        (item.kind != ReadingKind.thoughts &&
            item.ids.any((id) => id.endsWith('step:$step')));
    return [
      for (final ask in widget.asks)
        if (ask.kind != model.AskKind.budgetPaused &&
            ((ask.step != null && holds(ask.step!)) ||
                (last && (ask.step == null || !held.contains(ask.step)))))
          ask,
    ].where((ask) => ask.since.isBefore(now)).toList();
  }

  /// Every ask, for a transcript with no row to pin one to: with nothing to
  /// attach a card to, all of them are shown, including one whose request
  /// names a step this tree does not hold. What is waiting on the person is
  /// never dropped because the transcript is still empty.
  List<model.Ask> get _allAsks {
    final now = widget.now ?? DateTime.now();
    return [
      for (final ask in widget.asks)
        // A budget ask belongs to the banner above the composer, not to a
        // transcript row (agent control, decision 4).
        if (ask.kind != model.AskKind.budgetPaused && ask.since.isBefore(now))
          ask,
    ];
  }

  /// The live headline a "Jump to live" control carries: the newest row's
  /// first line, which is what the agent is doing now.
  String get _liveHeadline {
    if (_statusWords case final words?) return words;
    for (final row in _rows.reversed) {
      final step = widget.store.node(row.id)?.step;
      if (step != null && stepTitle(step).isNotEmpty) return stepTitle(step);
    }
    for (final row in _rows.reversed) {
      final text = widget.store.plainText(row.id);
      if (text.isEmpty) continue;
      return text.split('\n').first;
    }
    return 'Working';
  }

  /// The jump control's words: the live headline, and the count of the
  /// events the session appended while the person was reading older content.
  /// The count is the evidence's, never an estimate, and it is absent until
  /// something new arrived (design.md D4).
  String get _jumpLabel {
    final unseen = widget.view.unseen;
    final count = unseen == 0
        ? ''
        : unseen == 1
        ? ' · 1 new'
        : ' · $unseen new';
    return 'Jump to live$count · $_liveHeadline';
  }

  void _jumpToLive() {
    // Jumping to live reads the live end: the count of unseen events is
    // cleared and the rows that are the live end are taken as seen.
    widget.view.clearUnseen();
    _countSeen();
    _movingEarlier = false;
    widget.view.following = true;
    if (_controller.hasClients) {
      _controller.jumpTo(_controller.position.maxScrollExtent);
      _lastPixels = _controller.position.pixels;
    }
  }

  /// The least height that has room for the layout choice above the rows.
  static const _layoutChoiceHeight = Sizes.touch * 4;

  TranscriptLayout get _presentation {
    final kind = _kind;
    if (kind == TranscriptKind.worker) return TranscriptLayout.flat;
    return _preferences?.layoutFor(kind) ??
        widget.view.transcriptLayout ??
        (kind == TranscriptKind.chat
            ? TranscriptLayout.conversation
            : TranscriptLayout.flat);
  }

  void _choose(TranscriptLayout layout) {
    widget.view.transcriptLayout = layout;
    _preferences?.setLayout(_kind, layout);
  }

  @override
  Widget build(BuildContext context) {
    final following = widget.view.following;
    final handoff = widget.view.handoff;
    // The matches are counted for the find's query, and remembered in the
    // view so the match a person moved to is kept clamped to them.
    final matches = _matches();
    // A person who is not at the live end keeps the row they are reading
    // whatever the layout does to the rows above it (design.md D4).
    if (!following && _rows.isNotEmpty) _keepAnchorSoon();
    final boundary = widget.accessory?.call(Transcript.handoffBoundaryNodeId);
    // A short space, such as a phone with its keyboard up, is all for reading:
    // the layout choice comes back with the room for it.
    return LayoutBuilder(
      builder: (context, space) => Column(
        children: [
          ?boundary,
          if (handoff != null)
            _HandoffHeader(
              handoff: handoff,
              now: widget.now ?? DateTime.now(),
              onOpenTask: widget.onOpenHandoff,
              onOpenAssignment: widget.onOpenAssignment,
              onRetry: widget.onRetryAssignment,
            ),
          if (_rows.isNotEmpty &&
              _kind != TranscriptKind.worker &&
              space.maxHeight >= _layoutChoiceHeight)
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: Layout.pageSide),
              child: Align(
                child: ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: Layout.reading),
                  child: Align(
                    alignment: Alignment.centerRight,
                    child: Tabs(
                      tabs: const [TabItem('Bubbles'), TabItem('Flat')],
                      index: _presentation.index,
                      onChanged: (index) =>
                          _choose(TranscriptLayout.values[index]),
                    ),
                  ),
                ),
              ),
            ),
          if (widget.store.opener == null || widget.store.roots.isEmpty)
            if (widget.store.keptSince case final since?)
              Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: Layout.pageSide,
                  vertical: Space.s4,
                ),
                child: StateMessage.stale(
                  age: relativeAge(since, widget.now ?? DateTime.now()),
                  detail: 'Reading it again',
                ),
              ),
          if (widget.view.findOpen)
            _FindBar(
              view: widget.view,
              matches: matches.length,
              onClose: widget.view.closeFind,
            ),
          Expanded(
            child: Stack(
              fit: StackFit.expand,
              children: [
                Listener(
                  onPointerSignal: _onSignal,
                  child: NotificationListener<ScrollNotification>(
                    onNotification: _onScrollNotification,
                    child: SelectionLayer(
                      selection: _selection,
                      store: widget.store,
                      order: _publishShown(),
                      controller: _controller,
                      child: _rows.isEmpty
                          ? _asksAlone()
                          : Builder(
                              builder: (context) {
                                final items = _entries;
                                final heads = _agentHeads();
                                Widget row(BuildContext context, int index) {
                                  final item = items[index];
                                  final last = index == items.length - 1;
                                  final pinned = _asksFor(item, last);
                                  // A message whose spoken mark is under it (or
                                  // was, where its height is kept) takes its
                                  // bottom spacing from that block.
                                  final settling = _settling[item.id];
                                  final kept = _settledHeight[item.id];
                                  final followed =
                                      settling != null || kept != null;
                                  // A turn's footer follows its last drawn row, which
                                  // is the one before the next turn's first.
                                  final closes =
                                      last ||
                                      items[index + 1].turnId != item.turnId;
                                  final footer = !closes
                                      ? null
                                      : widget.turnFooter?.call(
                                          context,
                                          item.turnId,
                                        );
                                  return Align(
                                    alignment: Alignment.topCenter,
                                    child: ConstrainedBox(
                                      constraints: const BoxConstraints(
                                        maxWidth: Layout.reading,
                                      ),
                                      child: Column(
                                        crossAxisAlignment:
                                            CrossAxisAlignment.stretch,
                                        children: [
                                          if (heads.containsKey(item.id))
                                            TranscriptSpeaker(
                                              _kind == TranscriptKind.worker
                                                  ? 'Worker'
                                                  : 'Agent',
                                              at: heads[item.id],
                                            )
                                          // The answer stands clear of the steps.
                                          else if (!_bubbles &&
                                              item.kind == ReadingKind.answer)
                                            const SizedBox(height: Space.s12),
                                          PromptFollowed(
                                            words: followed,
                                            child: _arriving.contains(item.id)
                                                ? Arrive(
                                                    key: ValueKey(
                                                      'arrive/${item.id}',
                                                    ),
                                                    onDone: () =>
                                                        _arrived(item.id),
                                                    child: _itemWidget(item),
                                                  )
                                                : _itemWidget(item),
                                          ),
                                          if (closes)
                                            ?_hookTurnFor(context, item.turnId),
                                          if (settling case final words?)
                                            Padding(
                                              padding: const EdgeInsets.only(
                                                bottom: Space.s12,
                                              ),
                                              child: _SettledMark(
                                                key: ValueKey(
                                                  'settled/${item.id}',
                                                ),
                                                words: words,
                                                onClosed: (height) =>
                                                    _forgetSettled(
                                                      item.id,
                                                      height,
                                                    ),
                                              ),
                                            )
                                          else if (kept case final height?)
                                            Padding(
                                              padding: const EdgeInsets.only(
                                                bottom: Space.s12,
                                              ),
                                              child: SizedBox(height: height),
                                            ),
                                          for (final ask in pinned)
                                            _PinnedAsk(
                                              indent: widget.asksFlush
                                                  ? 0
                                                  : Sizes.row,
                                              ask: ask,
                                              now: widget.now,
                                              onAnswer: widget.onAnswer,
                                              namesHost: widget.asksNameHost,
                                            ),
                                          ?footer,
                                          if (last) ..._pending(),
                                          if (last) ?widget.tail,
                                          if (last) ?_statusLine(),
                                        ],
                                      ),
                                    ),
                                  );
                                }

                                final split = _splitOf(items);
                                if (split == null) {
                                  return ListView.builder(
                                    key: _listKey,
                                    controller: _controller,
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: Layout.pageSide,
                                      vertical: Space.s12,
                                    ),
                                    itemCount: items.length,
                                    itemBuilder: row,
                                  );
                                }
                                // Two halves growing away from the origin: only what
                                // is near the window is built, whichever way it goes.
                                return CustomScrollView(
                                  key: _listKey,
                                  controller: _controller,
                                  center: _originKey,
                                  slivers: [
                                    SliverPadding(
                                      padding: const EdgeInsets.fromLTRB(
                                        Layout.pageSide,
                                        Space.s12,
                                        Layout.pageSide,
                                        0,
                                      ),
                                      sliver: SliverList.builder(
                                        // A sliver out of sight still builds its
                                        // first child, at every patch: a sliver of
                                        // space costs nothing where a row does. It
                                        // has a height, or the list builds past it.
                                        itemCount: split + 1,
                                        itemBuilder: (context, index) =>
                                            index == 0
                                            ? const SizedBox(height: Space.s2)
                                            : row(context, split - index),
                                      ),
                                    ),
                                    SliverPadding(
                                      key: _originKey,
                                      padding: const EdgeInsets.fromLTRB(
                                        Layout.pageSide,
                                        0,
                                        Layout.pageSide,
                                        Space.s12,
                                      ),
                                      sliver: SliverList.builder(
                                        itemCount: items.length - split,
                                        itemBuilder: (context, index) =>
                                            row(context, split + index),
                                      ),
                                    ),
                                  ],
                                );
                              },
                            ),
                    ),
                  ),
                ),
                // Over the rows rather than above them: it comes and goes
                // while the list is moving, and must not move the list. A
                // finished transcript opened at its answer has no live end to
                // jump to until the person moves.
                if (!following &&
                    _rows.isNotEmpty &&
                    !(_rested && widget.view.unseen == 0))
                  Positioned(
                    left: Layout.pageSide,
                    right: Layout.pageSide,
                    bottom: Space.s8,
                    child: Center(
                      child: Surface.flush(
                        level: SurfaceLevel.card,
                        bordered: false,
                        radius: Radii.control,
                        child: Btn(
                          _jumpLabel,
                          icon: Glyphs.arrow_down,
                          // On a phone the button fills its touch target, so
                          // the ground behind it does not show around it.
                          tall:
                              MediaQuery.sizeOf(context).width < Layout.narrow,
                          onTap: _jumpToLive,
                        ),
                      ),
                    ),
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  /// Where Flat signs the agent: the first row of its part of each turn, and
  /// again after the person steers, each with the time the turn started.
  Map<String, DateTime?> _agentHeads() {
    if (_bubbles) return const {};
    final heads = <String, DateTime?>{};
    String? turn;
    var due = true;
    for (final item in _entries) {
      if (item.turnId != turn) {
        turn = item.turnId;
        due = true;
      }
      final node = widget.store.node(item.id);
      final message = node?.kind == 'message' ? node?.message : null;
      if (message != null && message.role == 'user') {
        // The person's words, or work assigned: what follows is the agent's.
        if (isPromptNode(node!) ||
            (message.contentType ?? '').trim().toLowerCase() == 'steering') {
          due = true;
        }
        continue;
      }
      // What the harness says is not the agent's.
      if (message?.role == 'system' || item.kind == ReadingKind.footnote) {
        continue;
      }
      if (due) {
        heads[item.id] = _turnStart(item.turnId);
        due = false;
      }
    }
    return heads;
  }

  /// When a turn started: its prompt's time, else the first time it records.
  DateTime? _turnStart(String turnId) {
    final root = widget.store.node(turnId);
    final nodes = [
      for (final id
          in root?.kind == 'turn'
              ? root?.children ?? const <String>[]
              : [turnId])
        ?widget.store.node(id),
    ];
    final prompt = nodes.where(isPromptNode).firstOrNull;
    final at =
        prompt?.message?.at ??
        [for (final node in nodes) node.step?.startedAt ?? node.message?.at]
            .nonNulls
            .firstOrNull;
    return _transcriptTime(at);
  }

  /// The rows a selection passes through and the text each shows, handed to
  /// the selection so that a copy holds what is on screen and nothing folded.
  List<String> _publishShown() {
    final order = <String>[];
    final entries = <String, ReadingEntry>{};
    for (final item in _entries) {
      // A closed group of calls stands for each of them; an open one is
      // followed by their own rows.
      if (item.kind == ReadingKind.calls) {
        if (!item.open) order.addAll(item.ids);
        continue;
      }
      if (widget.store.node(item.id) == null &&
          item.kind != ReadingKind.thoughts) {
        continue;
      }
      order.add(item.id);
      entries[item.id] = item;
      // The call in progress a chat draws inside the current step.
      if (item.kind == ReadingKind.current) order.addAll(item.ids.skip(1));
    }
    _selection
      ..drawn = order
      ..shown = (id) => _shownText(id, entries[id]);
    return order;
  }

  String _shownText(String id, ReadingEntry? item) {
    final node = widget.store.node(id);
    final whole = widget.store.plainText(id);
    final full = widget.view.density == Density.full;
    String lines(Iterable<String?> parts) => [
      for (final part in parts)
        if (part != null && part.trim().isNotEmpty) part.trim(),
    ].join('\n');
    if (item?.kind == ReadingKind.thoughts) {
      final thoughts = thoughtsOf(widget.store, item!.turnId);
      return lines([
        item.words,
        if (item.open)
          for (final thought in thoughts) ...[
            if (thoughts.length > 1 && thought.durationMs >= 1000)
              spanOf(Duration(milliseconds: thought.durationMs)),
            thought.text,
          ]
        else if (thoughts.length == 1)
          ThoughtLine.previewOf(thoughts.first.text),
      ]);
    }
    if (node == null) return whole;
    if (node.kind == 'thinking') {
      final thinking = node.thinking;
      if (thinking == null) return whole;
      final live = isLiveThinking(node);
      final open =
          widget.view.openChoice(live ? liveThoughtKey : thoughtsKey(id)) ??
          false;
      final words = live
          ? 'Thinking'
          : thoughtWords([
              (
                text: thinking.text.trim(),
                durationMs: thinking.durationMs ?? 0,
              ),
            ]);
      final text = thinking.text.trim();
      return lines([
        words,
        if (open)
          text
        else if (!live && text.isNotEmpty)
          ThoughtLine.previewOf(text),
      ]);
    }
    final step = node.step;
    if (step != null && item != null) {
      final current = item.kind == ReadingKind.current;
      final thoughts = <Thought>[
        for (final thought in step.thoughts ?? const [])
          if (thought.text.trim().isNotEmpty)
            (text: thought.text.trim(), durationMs: thought.durationMs ?? 0),
      ];
      final thoughtsOpen =
          full && (widget.view.openChoice(thoughtsKey(id)) ?? false);
      return lines([
        stepTitle(step),
        if (current || item.open) step.rest,
        if (full && thoughts.isNotEmpty) thoughtWords(thoughts),
        if (thoughtsOpen)
          for (final thought in thoughts) ...[
            if (thoughts.length > 1 && thought.durationMs >= 1000)
              spanOf(Duration(milliseconds: thought.durationMs)),
            thought.text,
          ]
        else if (full && thoughts.length == 1)
          ThoughtLine.previewOf(thoughts.first.text),
      ]);
    }
    final tool = node.tool;
    if (tool != null) {
      final needle = widget.view.findOpen
          ? widget.view.findQuery.trim().toLowerCase()
          : '';
      return lines([
        for (final (index, call)
            in (tool.calls ?? const <WireCall>[]).indexed) ...[
          call.target ?? call.summaryLine ?? call.summary,
          if (call.target != null) call.summaryLine,
          if (full ||
              widget.view.openChoice(_callKey(id, call, index)) == true ||
              (needle.isNotEmpty &&
                  _callOutput(call).toLowerCase().contains(needle)))
            _callOutput(call),
        ],
        tool.running?.subject ?? tool.running?.target,
        tool.running?.output,
      ]);
    }
    if (widget.store.wakeUp(id) case final wake?) {
      final open = widget.view.openChoice(promptKey(id)) ?? false;
      return open ? wake.text : wake.words;
    }
    if (item?.kind == ReadingKind.prompt) {
      final content = node.message?.content ?? '';
      final job = _jobFor(item!);
      if (job == null &&
          (_presentation == TranscriptLayout.conversation ||
              !isLongPrompt(content))) {
        return whole;
      }
      return lines([
        job?.title,
        job?.sentence,
        if (item.open) content else if (job == null) firstParagraph(content),
      ]);
    }
    final findings = _job?.findings;
    if (item?.kind == ReadingKind.answer &&
        item!.lastTurn &&
        findings != null) {
      return lines([
        findingsHeading(findings),
        for (final finding in findings) ...[
          finding.title,
          finding.detail,
          finding.file,
        ],
        if (item.open) whole,
      ]);
    }
    return whole;
  }

  /// One turn's hook evidence, activity and blocked-completion card, drawn
  /// once beside its report, or null for a turn with none.
  Widget? _hookTurnFor(BuildContext context, String turnId) {
    final root = widget.store.node(turnId);
    if (root == null) return null;
    final hasEvidence = root.hookEvidence != null;
    final hasActivity = (root.hookActivity ?? const []).isNotEmpty;
    final hasBlocked = root.blockedCompletion != null;
    if (!hasEvidence && !hasActivity && !hasBlocked) return null;
    return HookTurn(
      key: ValueKey('hooks/${root.id}'),
      turn: root,
      hooks: widget.hooks,
    );
  }

  /// One row's widget, wrapped in the anchor the reading place is kept by
  /// and drawn under the accessories of the nodes it stands for.
  Widget _itemWidget(ReadingEntry item) => _RowAnchor(
    id: item.id,
    targets: _rowContexts,
    child: _withAccessory(_accessoryIds(item), _entryBody(item)),
  );

  /// The node ids whose accessories belong above this row. The thoughts line
  /// stands for its thinking nodes, but a step's card belongs above the
  /// step's own row, not above the line that holds its thoughts — unless the
  /// step has no row of its own to carry it.
  Iterable<String> _accessoryIds(ReadingEntry item) {
    if (item.kind != ReadingKind.thoughts) return item.ids;
    final drawn = {for (final entry in _entries) entry.id};
    return item.ids.where(
      (id) => widget.store.node(id)?.kind != 'step' || !drawn.contains(id),
    );
  }

  Widget _node(ReadingEntry item, {int? depth}) => SelectableRow(
    nodeId: item.id,
    child: _Row(
      nodeId: item.id,
      depth: widget.flush || _flushCall(item) ? 0 : depth ?? item.depth,
      turnHeader: widget.turnHeader,
      links: _links,
      store: widget.store,
      view: widget.view,
      density: widget.view.density,
      onOpen: widget.onOpenNode,
      onOpenSubagent: widget.onOpenSubagent,
      job: _jobFor(item),
      layout: _presentation,
      worker: _kind == TranscriptKind.worker,
      now: widget.now,
      onDisclose: _disclose,
      onOpenChanges: widget.onOpenChanges,
      hideRunning: _runningBelowFor(item.id),
    ),
  );

  /// Whether the status line below names the running call, so the call's own
  /// row is not drawn a second time above it (P9).
  ///
  /// This is the one condition `_layout` passes as `runningBelow` and
  /// `_runningBelowFor` reads, so the reading layout and the call rows never
  /// disagree: a lost connection or a question does not name the call, and a
  /// call that is never folded keeps its row (with its live line hidden, so
  /// the status line names it only once).
  bool get _namesRunningCall =>
      widget.progress != null && _progress?.kind == ProgressKind.running;

  /// Whether the status line below names the live thinking, so its node has
  /// no row of its own above it.
  bool get _namesThinking =>
      widget.progress != null && _progress?.kind == ProgressKind.thinking;

  /// Whether the running call this row is belongs to the status line below:
  /// it is named there, and not a second time above it (P9).
  bool _runningBelowFor(String nodeId) {
    if (_namesThinking) {
      final node = widget.store.node(nodeId);
      if (node != null && node.kind == 'thinking' && isLiveThinking(node)) {
        return true;
      }
    }
    if (!_namesRunningCall) return false;
    final node = widget.store.node(nodeId);
    if (node == null || node.tool?.running == null) return false;
    final roots = widget.store.roots;
    if (roots.isEmpty) return false;
    final last = roots.last;
    if (node.parent == last) return true;
    final step = node.parent == null ? null : widget.store.node(node.parent!);
    if (step?.kind != 'step') return false;
    final root = widget.store.node(last);
    return root?.kind == 'turn' &&
        (root?.children?.contains(step!.id) ?? false);
  }

  /// The job a prompt's card names: the thread's first prompt is the
  /// factory's, and so is every later one long enough to be a card. A card
  /// that is not the last turn's names no round it cannot be sure of.
  FactoryJob? _jobFor(ReadingEntry item) {
    final job = _job;
    final message = widget.store.node(item.id)?.message;
    if (job == null || message == null) return null;
    return item.firstTurn || isLongPrompt(message.content) ? job : null;
  }

  /// Whether a call in a log sits where the steps do, its own inset being the
  /// one step of indent. A call inside an open group keeps a second.
  bool _flushCall(ReadingEntry item) {
    if (_bubbles || widget.view.density == Density.full) return false;
    final group = _groupOf(item.id);
    return group == null || !(group.isGrouped || group.count > 1);
  }

  Widget _indented(ReadingEntry item, Widget child) =>
      item.depth == 0 || widget.flush || !_bubbles
      ? child
      : Padding(
          padding: const EdgeInsets.only(left: Space.s24),
          child: child,
        );

  Widget _entryBody(ReadingEntry item) {
    final view = widget.view;
    switch (item.kind) {
      case ReadingKind.prompt || ReadingKind.node:
        return _node(item);
      case ReadingKind.thoughts:
        final thoughts = thoughtsOf(widget.store, item.turnId);
        return SelectableRow(
          nodeId: item.id,
          child: ThoughtLine(
            words: item.words,
            thoughts: [
              for (final thought in thoughts)
                (
                  text: thought.text,
                  time: thoughts.length > 1 && thought.durationMs >= 1000
                      ? spanOf(Duration(milliseconds: thought.durationMs))
                      : null,
                ),
            ],
            open: item.open,
            onToggle: () => _disclose(thoughtsKey(item.turnId), !item.open),
          ),
        );
      case ReadingKind.answer:
        final findings = _job?.findings;
        if (findings == null || !item.lastTurn) return _node(item);
        return SelectableRow(
          nodeId: item.id,
          child: _ReviewAnswer(
            findings: findings,
            open: item.open,
            onToggle: () => _disclose(writtenKey(item.turnId), !item.open),
            written: _Row(
              nodeId: item.id,
              depth: 0,
              links: _links,
              layout: _presentation,
              store: widget.store,
              view: view,
            ),
          ),
        );
      case ReadingKind.workLine:
        final heading = widget.workHeading?.call(item.ids, item.duration);
        return WorkLine(
          quiet: _bubbles,
          words: heading?.words ?? item.words,
          lead: heading?.open,
          failed: item.failure,
          open: item.open,
          onTap: () => _disclose(workKey(item.turnId), !item.open),
        );
      case ReadingKind.earlier:
        return WorkLine(
          quiet: _bubbles,
          words: item.words,
          open: item.open,
          onTap: () => _disclose(earlierKey(item.turnId), !item.open),
        );
      case ReadingKind.footnote:
        final e = Ember.of(context);
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            WorkLine(
              quiet: _bubbles,
              words: item.words,
              open: item.open,
              onTap: () => _disclose(footnoteKey(item.turnId), !item.open),
            ),
            if (item.open)
              for (final line in item.lines)
                Padding(
                  padding: const EdgeInsets.only(bottom: Space.s6),
                  child: Text(line, style: e.small.tint(e.muted)),
                ),
          ],
        );
      case ReadingKind.step || ReadingKind.current:
        return _step(item);
      case ReadingKind.calls:
        final group = item.group!;
        if (group.kind == ActivityKind.diagnostics) {
          return _indented(
            item,
            SelectableRow(
              nodeId: item.id,
              child: _DiagnosticRow(group: group, store: widget.store),
            ),
          );
        }
        return _indented(
          item,
          SelectableRow(
            nodeId: item.id,
            child: _GroupRow(
              group: group,
              store: widget.store,
              selected: group.ids.contains(view.cursor),
              expanded: item.open,
              onToggle: () {
                if (!item.open) view.following = false;
                view.toggleGroup(group.firstId);
              },
              onOpenSubagent: widget.onOpenSubagent,
            ),
          ),
        );
      case ReadingKind.end:
        final e = Ember.of(context);
        // A restart stopped the last turn: the person may send the same
        // request again. A turn the bridge started cannot be.
        final again =
            item.words == stoppedByRestart &&
                item.lastTurn &&
                widget.onRunAgain != null
            ? promptToRunAgain(widget.store, item.turnId)
            : null;
        return Padding(
          padding: const EdgeInsets.only(bottom: Space.s12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                item.words,
                style: e.reading.tint(
                  item.words.startsWith('Failed') ? e.err : e.muted,
                ),
              ),
              if (again != null) ...[
                const SizedBox(height: Space.s8),
                Tip(
                  message:
                      'Sends the same request again. Anything already done '
                      'stays done.',
                  child: Btn(
                    _sendingAgain == item.turnId ? 'Sending…' : 'Run again',
                    onTap: _sendingAgain == item.turnId
                        ? null
                        : () => _runAgain(item.turnId, again),
                  ),
                ),
              ],
            ],
          ),
        );
    }
  }

  /// A step as one row, or — while it is being worked on — under a larger
  /// heading with its narration.
  Widget _step(ReadingEntry item) {
    final node = widget.store.node(item.id);
    final step = node?.step;
    if (node == null || step == null) return const SizedBox.shrink();
    final current = item.kind == ReadingKind.current;
    final title = stepTitle(step);
    final rest = (step.rest ?? '').trim();
    final children = node.children ?? const <String>[];
    final failed = failedCallsIn(widget.store, item.id);
    final label = (step.label ?? '').trim();
    final calls = [
      for (final id in children) ...?widget.store.node(id)?.tool?.calls,
    ].length;
    final result = failed > 0
        ? '$failed failed'
        : step.headline.trim().isNotEmpty && label.isNotEmpty
        ? label
        : _Row.took(step);
    final foldable = children.isNotEmpty || (!current && rest.isNotEmpty);
    final running = children.any(
      (id) => widget.store.node(id)?.tool?.running != null,
    );
    final heading = title.isNotEmpty
        ? title
        : calls > 0
        ? (calls == 1 ? '1 call' : '$calls calls')
        : '';
    final body = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (heading.isNotEmpty)
          StepHeader(
            headline: heading,
            result: result,
            resultFailed: failed > 0,
            // The call in progress carries the running mark itself.
            live: current && (node.live ?? false) && !running,
            foldable: foldable,
            folded: !item.open,
            onTap: foldable
                ? () => _disclose(stepKey(item.id), !item.open)
                : widget.onOpenNode == null
                ? null
                : () => widget.onOpenNode!(item.id),
          ),
        if ((current || item.open) && rest.isNotEmpty)
          _Row.prose(rest, widget.links),
      ],
    );
    if (!current || !_bubbles) {
      return SelectableRow(nodeId: item.id, child: body);
    }
    // In a chat, what the agent is doing now is its newest bubble.
    return AgentBubble(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SelectableRow(nodeId: item.id, child: body),
          // A heading alone ends with no space of its own.
          if (rest.isEmpty && item.ids.every((id) => id == item.id))
            const SizedBox(height: Space.s12),
          for (final id in item.ids)
            if (id != item.id)
              SelectableRow(
                nodeId: id,
                child: _Row(
                  nodeId: id,
                  depth: 0,
                  store: widget.store,
                  view: widget.view,
                  layout: _presentation,
                  now: widget.now,
                  onOpen: widget.onOpenNode,
                  onOpenSubagent: widget.onOpenSubagent,
                  onDisclose: _disclose,
                ),
              ),
        ],
      ),
    );
  }

  /// [child] with the caller-supplied accessories for [ids] drawn above it,
  /// or [child] unchanged when no accessory is wired or none is returned for
  /// any of the ids.
  ///
  /// An accessory is drawn for the node its evidence belongs to: a card never
  /// moves to a parent message, and folding a row never drops the card that
  /// resolved for a node inside it.
  Widget _withAccessory(Iterable<String> ids, Widget child) {
    final build = widget.accessory;
    if (build == null) return child;
    final accessories = <Widget>[];
    for (final id in ids) {
      final accessory = build(id);
      if (accessory != null) accessories.add(accessory);
    }
    if (accessories.isEmpty) return child;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [...accessories, child],
    );
  }

  /// The asks alone, when the transcript has no row to pin them to: the same
  /// [_PinnedAsk] the rows carry, so a thread that has not happened yet still
  /// offers what is waiting on the person. What [Transcript.empty] says, when
  /// the rows are missing rather than not written yet, leads them.
  Widget _asksAlone() {
    final asks = _allAsks;
    final tail = widget.tail;
    final pending = _pending();
    final status = _statusLine();
    // A message on its way says more than the words for having none.
    final empty = pending.isEmpty ? widget.empty : null;
    final lead = empty == null ? 0 : 1;
    final tailAt = asks.length + (pending.isEmpty ? 0 : 1);
    final statusAt = tailAt + (tail == null ? 0 : 1);
    return ListView.builder(
      key: _listKey,
      controller: _controller,
      padding: const EdgeInsets.symmetric(
        horizontal: Layout.pageSide,
        vertical: Space.s12,
      ),
      itemCount: lead + statusAt + (status == null ? 0 : 1),
      itemBuilder: (context, index) {
        if (index < lead) {
          return Align(
            alignment: Alignment.topCenter,
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.reading),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: Space.s24),
                child: empty,
              ),
            ),
          );
        }
        final at = index - lead;
        if (status != null && at == statusAt) {
          return Align(
            alignment: Alignment.topCenter,
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.reading),
              child: status,
            ),
          );
        }
        if (pending.isNotEmpty && at == asks.length) {
          return Align(
            alignment: Alignment.topCenter,
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.reading),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: pending,
              ),
            ),
          );
        }
        if (tail != null && at == tailAt) {
          return Align(
            alignment: Alignment.topCenter,
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.reading),
              child: SizedBox(width: double.infinity, child: tail),
            ),
          );
        }
        final ask = asks[at];
        return Align(
          alignment: Alignment.topCenter,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: Layout.reading),
            child: _PinnedAsk(
              namesHost: widget.asksNameHost,
              indent: widget.asksFlush ? 0 : Sizes.row,
              ask: ask,
              now: widget.now,
              onAnswer: widget.onAnswer,
            ),
          ),
        );
      },
    );
  }
}

/// The words under a message that just arrived: they fade at the base motion
/// and hand back the height they held, so the prompt over them does not move.
class _SettledMark extends StatefulWidget {
  const _SettledMark({super.key, required this.words, required this.onClosed});

  final String words;

  /// Told the height the words held once they have closed.
  final void Function(double height) onClosed;

  @override
  State<_SettledMark> createState() => _SettledMarkState();
}

class _SettledMarkState extends State<_SettledMark>
    with SingleTickerProviderStateMixin {
  late final AnimationController _fade = AnimationController(
    vsync: this,
    value: 1,
  );
  late final CurvedAnimation _curve = CurvedAnimation(
    parent: _fade,
    curve: Motion.curve,
  );
  final _mark = GlobalKey();
  bool _started = false;
  bool _closed = false;
  double _height = 0;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (_started) return;
    _started = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final box = _mark.currentContext?.findRenderObject() as RenderBox?;
      final height = box?.size.height ?? 0;
      _height = height;
      final wait = Motion.of(context, Motion.base);
      if (wait == Duration.zero) {
        _finish(height);
        return;
      }
      _fade.duration = wait;
      _fade.addStatusListener((status) {
        if (status == AnimationStatus.dismissed) _finish(height);
      });
      _fade.reverse();
    });
  }

  void _finish(double height) {
    if (_closed) return;
    _closed = true;
    if (mounted) widget.onClosed(height);
  }

  @override
  void dispose() {
    if (!_closed) {
      // The row left the tree mid-fade (scrolled off, or the layout changed):
      // hand back the height it held after this frame, so the transcript
      // forgets the mark and the prompt keeps its place if the row comes
      // back.
      _closed = true;
      final height = _height;
      final onClosed = widget.onClosed;
      WidgetsBinding.instance.addPostFrameCallback((_) => onClosed(height));
    }
    _curve.dispose();
    _fade.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => FadeTransition(
    opacity: _curve,
    alwaysIncludeSemantics: true,
    child: KeyedSubtree(key: _mark, child: SentMark(widget.words, tick: true)),
  );
}

/// The handoff a thread is the source of, capped and scrolled above the
/// conversation: it belongs to the thread rather than to one row, so it stays
/// where a person can see it while the work it sent runs elsewhere.
class _HandoffHeader extends StatelessWidget {
  const _HandoffHeader({
    required this.handoff,
    required this.now,
    this.onOpenTask,
    this.onOpenAssignment,
    this.onRetry,
  });

  final HandoffView handoff;
  final DateTime now;
  final void Function(Place place)? onOpenTask;
  final void Function(Place place)? onOpenAssignment;
  final Future<void> Function(String assignmentId)? onRetry;

  @override
  Widget build(BuildContext context) {
    return ConstrainedBox(
      constraints: const BoxConstraints(maxHeight: Layout.inspector),
      child: SingleChildScrollView(
        padding: const EdgeInsets.fromLTRB(
          Layout.pageSide,
          Space.s12,
          Layout.pageSide,
          0,
        ),
        child: Align(
          alignment: Alignment.topCenter,
          heightFactor: 1,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: Layout.reading),
            child: HandoffBand(
              handoff: handoff,
              now: now,
              onOpenTask: onOpenTask,
              onOpenAssignment: onOpenAssignment,
              onRetry: onRetry,
            ),
          ),
        ),
      ),
    );
  }
}

/// One thread's handoff (agent-first Studio, task 7): the coordinated task the
/// thread handed work to, a row per target project with its state and thread
/// link, and the result the daemon reported back.
///
/// It draws what the model holds and posts nothing itself: opening the task, a
/// thread and retrying one assignment are the host's actions, so the same band
/// serves a thread's transcript and Marshal's own destination. A blocked
/// assignment shows the ask it is waiting on; a failed one offers a retry that
/// names exactly that assignment; a view whose read failed says how old it is
/// rather than presenting it as current.
class HandoffBand extends StatefulWidget {
  const HandoffBand({
    super.key,
    required this.handoff,
    required this.now,
    this.onOpenTask,
    this.onOpenAssignment,
    this.onRetry,
  });

  /// The handoff to draw.
  final HandoffView handoff;

  /// What a row's age is measured against.
  final DateTime now;

  /// Opens the coordinated task; null leaves the header a fact.
  final void Function(Place place)? onOpenTask;

  /// Opens an assignment's thread; null leaves the row without a link.
  final void Function(Place place)? onOpenAssignment;

  /// Starts one failed assignment's retry. The future completing is the
  /// answer the control waits on, so the retry reads as pending until the
  /// daemon answers; null leaves the failure a fact.
  final Future<void> Function(String assignmentId)? onRetry;

  @override
  State<HandoffBand> createState() => _HandoffBandState();
}

/// One retry at a time: while a retry waits for its answer, its own button
/// reads *Retrying…* and nothing else can be asked, so a second press cannot
/// send the same assignment twice (§9: an action taken is acknowledged at
/// once and shows as pending until the daemon confirms it).
class _HandoffBandState extends State<HandoffBand> {
  /// The assignment whose retry is in flight, by id; null when none is.
  String? _retrying;

  Future<void> _retry(String assignmentId) async {
    final retry = widget.onRetry;
    if (retry == null || _retrying != null) return;
    setState(() => _retrying = assignmentId);
    try {
      await retry(assignmentId);
    } finally {
      if (mounted) setState(() => _retrying = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final handoff = widget.handoff;
    final now = widget.now;
    final onOpenTask = widget.onOpenTask;
    final onOpenAssignment = widget.onOpenAssignment;
    final e = Ember.of(context);
    final task = handoff.task;
    final result = (handoff.result ?? '').trim();
    return Box(
      // Something waiting on a person makes the group draw attention; a failure
      // does not shout, because its row already says so in words and colour.
      tone: handoff.blocked ? BoxTone.attention : BoxTone.plain,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Label(
            'Handoff',
            count: handoff.rows.length,
            link: task == null || onOpenTask == null
                ? null
                : LabelLink('Open Marshal task', onTap: () => onOpenTask(task)),
          ),
          const SizedBox(height: Space.s8),
          if (task == null)
            Text(
              'Marshal is coordinating this agent’s work.',
              style: e.small.tint(e.muted),
            )
          else
            Text(
              'Marshal is coordinating this agent’s work in “${handoff.name}”.',
              style: e.small.tint(e.muted),
            ),
          const SizedBox(height: Space.s8),
          if (handoff.rows.isEmpty)
            Text(
              'Nothing has been assigned to another project yet.',
              style: e.small.tint(e.muted),
            )
          else
            Rows([
              for (final row in handoff.rows)
                RowItem(
                  name: row.name,
                  description: _description(row),
                  value: row.updatedAt == null
                      ? null
                      : relativeAge(row.updatedAt!, now),
                  onTap: row.thread == null || onOpenAssignment == null
                      ? null
                      : () => onOpenAssignment(row.thread!),
                ),
            ]),
          for (final row in handoff.rows)
            if (row.retryable && widget.onRetry != null)
              Padding(
                padding: const EdgeInsets.only(top: Space.s8),
                child: Align(
                  alignment: Alignment.centerLeft,
                  child: Btn(
                    row.id == _retrying ? 'Retrying…' : 'Retry ${row.name}',
                    icon: Glyphs.arrow_clockwise,
                    onTap: _retrying == null ? () => _retry(row.id) : null,
                  ),
                ),
              ),
          if (result.isNotEmpty) ...[
            const SizedBox(height: Space.s12),
            const Label('Result'),
            const SizedBox(height: Space.s4),
            Notice(text: result),
            if (handoff.resultAt != null)
              Text(
                'Reported ${relativeAge(handoff.resultAt!, now)} ago',
                style: e.monoSmall.tint(e.muted),
              ),
          ],
          if (handoff.stale) ...[
            const SizedBox(height: Space.s8),
            Text(
              handoff.observedAt == null
                  ? 'This handoff could not be read again, so it may be behind.'
                  : 'Last observed ${relativeAge(handoff.observedAt!, now)} ago; '
                        'this handoff may be behind.',
              style: e.small.tint(e.muted),
            ),
          ],
        ],
      ),
    );
  }

  /// What one assignment's row says: where it stands, the thread it resolved to,
  /// and — for one blocked on a person — the ask it is waiting on, in the ask's
  /// own words.
  static String _description(HandoffAssignmentRow row) {
    final parts = <String>[row.stateWords];
    if (row.remote) parts.add('on ${row.host.trim()}');
    final recovery = row.recovery;
    if (recovery != null && recovery.trim().isNotEmpty) {
      parts.add(recovery.trim());
    }
    if (row.threadTitle.trim().isNotEmpty) {
      parts.add('agent: ${row.threadTitle.trim()}');
    }
    if (row.blocked && row.askLine.isNotEmpty) {
      parts.add('ask: ${row.askLine}');
    }
    return parts.join(' · ');
  }
}

/// One ask, pinned in the transcript at the step that raised it: the same
/// `AskCard` the Inbox draws, so answering it here or there is one action
/// (spec decision 9).
class _PinnedAsk extends StatelessWidget {
  const _PinnedAsk({
    required this.indent,
    required this.ask,
    this.now,
    this.onAnswer,
    this.namesHost = true,
  });

  final bool namesHost;
  final double indent;

  final model.Ask ask;
  final DateTime? now;
  final AnswerAsk? onAnswer;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: EdgeInsets.only(left: indent, bottom: Space.s12),
      child: AnswerableAsk(
        // The card's own state — a reply field, what was typed, the last
        // action — belongs to this ask, not to this position: an ask answered
        // and dropped must not hand its open field to the one that takes its
        // place (F9 decision 9, the same key the Inbox and the Overview use).
        key: ValueKey(ask.key),
        ask: ask,
        placement: AskPlacement.thread,
        now: now ?? DateTime.now(),
        onAnswer: onAnswer,
        namesHost: namesHost,
      ),
    );
  }
}

String _callKey(String id, WireCall call, int index) =>
    'call:$id:${call.callID ?? index}';

String _callOutput(WireCall call) {
  final output = call.output ?? '';
  return output.isNotEmpty ? output : call.error ?? '';
}

DateTime? _transcriptTime(int? millis) => millis == null || millis <= 0
    ? null
    : DateTime.fromMillisecondsSinceEpoch(millis);

/// One row, drawn by the node's kind at the view's density.
class _Row extends StatelessWidget {
  const _Row({
    required this.nodeId,
    required this.depth,
    required this.store,
    required this.view,
    this.density = Density.reading,
    this.onOpen,
    this.onOpenSubagent,
    this.turnHeader,
    this.links,
    this.job,
    this.onDisclose,
    this.onOpenChanges,
    this.layout = TranscriptLayout.flat,
    this.worker = false,
    this.now,
    this.hideRunning = false,
  });

  final FactoryJob? job;
  final void Function(String key, bool open)? onDisclose;
  final void Function(String host, String itemID)? onOpenChanges;

  final Widget? Function(BuildContext context, WireNode prompt)? turnHeader;
  final TranscriptLinks? links;
  final String nodeId;
  final int depth;
  final StackStore store;
  final ThreadViewState view;
  final Density density;
  final TranscriptLayout layout;
  final bool worker;

  /// Whether the running call this row holds is named by the status line
  /// below, so its own live row is not drawn a second time.
  final bool hideRunning;

  final DateTime? now;
  final void Function(String nodeId)? onOpen;
  final void Function(int subagentId)? onOpenSubagent;

  @override
  Widget build(BuildContext context) {
    final node = store.node(nodeId);
    if (node == null) return const SizedBox.shrink();
    final full = density == Density.full;
    final selected = view.cursor == nodeId;
    final pad = Padding(
      padding: const EdgeInsets.only(bottom: Space.s4),
      child: _body(context, node, full: full, selected: selected),
    );
    if (depth == 0) return pad;
    return Padding(
      padding: const EdgeInsets.only(left: Space.s24),
      child: pad,
    );
  }

  Widget _body(
    BuildContext context,
    WireNode node, {
    required bool full,
    required bool selected,
  }) {
    switch (node.kind) {
      case 'message':
      case 'final':
        final message = node.message;
        if (message == null) return const SizedBox.shrink();
        if (message.role == 'user') {
          // A steer is the person's own mid-turn words: signed and drawn
          // apart from a turn's prompt, never as a failure.
          if ((message.contentType ?? '').trim().toLowerCase() == 'steering') {
            final flat = layout == TranscriptLayout.flat;
            return TurnPrompt(
              text: message.content,
              speaker: flat ? 'You steered' : null,
              note: flat ? null : 'You steered',
              at: _transcriptTime(message.at),
            );
          }
          if (store.wakeUp(node.id) case final wake?) {
            return _WakeUp(
              wake: wake,
              open: view.openChoice(promptKey(node.id)) ?? false,
              onTap: (open) => onDisclose?.call(promptKey(node.id), open),
            );
          }
          final header = turnHeader?.call(context, node);
          if (header != null) return header;
          // A report that arrived as a message is not the person's words.
          if (!isPromptNode(node)) return Notice(text: message.content);
          return _prompt(context, message.content, message.at);
        }
        // A system message is the harness speaking: a snapshot warning, a
        // rollback, a compaction. Drawn as narration it would read as the
        // agent's own words (design-system.md §5), and the rollback loss
        // stays visible on its first line even when repeated warnings
        // collapse.
        if (message.role == 'system') {
          return Notice(text: _rollbackFirst(message.content));
        }
        if (message.content.trim().isEmpty) return const SizedBox.shrink();
        final words = prose(message.content, links);
        return layout == TranscriptLayout.conversation
            ? AgentBubble(child: words)
            : words;
      case 'step':
        final step = node.step;
        if (step == null) return const SizedBox.shrink();
        final title = stepTitle(step);
        final rest = (step.rest ?? '').trim();
        final children = node.children ?? const <String>[];
        final thoughts = <({String text, int durationMs})>[
          for (final thought in step.thoughts ?? const [])
            if (thought.text.trim().isNotEmpty)
              (text: thought.text, durationMs: thought.durationMs ?? 0),
        ];
        // A headless beat draws its rows on their own, with no prominent
        // empty row.
        if (title.isEmpty && rest.isEmpty) {
          if (!full || thoughts.isEmpty) return const SizedBox.shrink();
          // Its children draw their own rows; the step's thoughts still
          // belong here, where they happened.
          return _thoughtLineFor(thoughtsKey(nodeId), thoughts);
        }
        final foldable = children.isNotEmpty;
        final header = StepHeader(
          headline: title,
          result: took(step),
          live: node.live ?? false,
          foldable: foldable,
          folded: view.folded(nodeId),
          onTap: foldable
              ? () => view.toggleFold(nodeId)
              : (onOpen == null ? null : () => onOpen!(nodeId)),
        );
        if (!full || thoughts.isEmpty) return header;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [header, _thoughtLineFor(thoughtsKey(nodeId), thoughts)],
        );
      case 'tool':
        final tool = node.tool;
        if (tool == null) return const SizedBox.shrink();
        // A word the find matched in a call's output is shown with it.
        final needle = view.findOpen ? view.findQuery.trim().toLowerCase() : '';
        final showLive = tool.running != null && !hideRunning;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (index, call)
                in (tool.calls ?? const <WireCall>[]).indexed)
              _toolCall(tool, call, index, needle, full, selected),
            // The row that started a subagent opens it (agent control,
            // decision 1) through a compact child link rather than a
            // generic Open card. A row with no callback goes nowhere
            // rather than offering a control that cannot work.
            if ((tool.subagentID ?? 0) > 0 && onOpenSubagent != null)
              _SubagentLink(
                id: tool.subagentID!,
                onOpen: () => onOpenSubagent!(tool.subagentID!),
              ),
            if (showLive)
              LiveRow(
                headline:
                    '${tool.verb ?? tool.display} ${tool.running!.subject ?? tool.running!.target ?? ''}'
                        .trim(),
                detail: tool.running!.output,
                inline: true,
                startedAt: _transcriptTime(tool.running!.startedAt),
                now: now,
                mono: true,
              ),
          ],
        );
      case 'completion':
        final completion = node.completion;
        if (completion == null) return const SizedBox.shrink();
        // A finished job is a notice: its label and outcome lead, its summary
        // keeps its place beside them, and the error it carries, when it
        // carries one, is the second line, folded — otherwise a failure reads
        // exactly like a finish (design-system.md §5; spec: reports and
        // errors are distinct). A user interruption is drawn neutrally, never
        // as a failure.
        final interrupted = _completionInterrupted(completion);
        final head = [
          '${completion.label} ${interrupted ? 'interrupted' : completion.outcome}',
          if (!interrupted && completion.summary != null) completion.summary!,
        ].join(' · ');
        final text = [
          head,
          if (!interrupted && (completion.error ?? '').isNotEmpty)
            completion.error!,
        ].join('\n');
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Notice(text: text),
            if (full && (completion.output ?? '').isNotEmpty)
              OutputBlock(
                text: completion.output!,
                truncated: completion.truncated ?? false,
              ),
          ],
        );
      case 'thinking':
        final thinking = node.thinking;
        if (thinking == null) return const SizedBox.shrink();
        final live = isLiveThinking(node);
        if (live) {
          if (hideRunning) return const SizedBox.shrink();
          final open = view.openChoice(liveThoughtKey) ?? false;
          return StatusLine(
            'Thinking',
            since: _transcriptTime(thinking.startedAt),
            now: now,
            thinking: true,
            child: ThinkingPeek(
              thinking.text,
              open: open,
              onToggle: () => onDisclose?.call(liveThoughtKey, !open),
            ),
          );
        }
        if (thinking.text.trim().isEmpty) return const SizedBox.shrink();
        return _thoughtLineFor(
          thoughtsKey(nodeId),
          [(text: thinking.text, durationMs: thinking.durationMs ?? 0)]
              .toList(),
        );
      case 'runEvent':
        final event = node.runEvent;
        if (event == null) return const SizedBox.shrink();
        // The kind, led by a capital, opens the notice, so a run event does
        // not read as the agent narrating its own steps. Title, body (full
        // density only) and detail keep their order beneath it.
        final kind = _capitalize(event.kind.trim());
        final head = [
          if (kind.isNotEmpty) kind,
          if (event.title != null) event.title!,
        ].join(' · ');
        final text = [
          if (head.isNotEmpty) head,
          if (full && event.body != null) event.body!,
          if (event.detail != null) event.detail!,
        ].join('\n');
        return Notice(text: text);
      case 'plan':
        final plan = node.plan;
        if (plan == null) return const SizedBox.shrink();
        // How far the plan has got leads, always: the active task is the
        // addition to the count, not a replacement for it (spec finding 3).
        final active = plan.activeText;
        return LiveRow(
          headline:
              '${plan.done} of ${plan.total}'
              '${active != null && active.isNotEmpty ? ' · $active' : ''}',
          inline: true,
        );
      case 'receipt':
        final receipt = node.receipt;
        if (receipt == null) return const SizedBox.shrink();
        // The receipt closes the turn, so it stands apart from the rows above
        // it and from the ask pinned beneath it (spec finding 4).
        return Padding(
          padding: const EdgeInsets.only(top: Space.s8, bottom: Space.s12),
          child: Text(
            [
              '${receipt.steps} steps',
              '${receipt.tools} calls',
              '${receipt.files} files',
              if (receipt.usage != null) receipt.usage!,
            ].join(' · '),
            style: Ember.of(context).monoSmall.tint(Ember.of(context).muted),
          ),
        );
      default:
        final text = store.plainText(nodeId);
        if (text.isEmpty) return const SizedBox.shrink();
        return prose(text, links);
    }
  }

  /// One line for a step's or a node's finished thinking, under its header
  /// in the Everything view, keyed [keyId].
  Widget _thoughtLineFor(
    String keyId,
    List<({String text, int durationMs})> thoughts,
  ) {
    final open = view.openChoice(keyId) ?? false;
    return ThoughtLine(
      words: thoughtWords(thoughts),
      thoughts: [
        for (final thought in thoughts)
          (
            text: thought.text,
            time: thoughts.length > 1 && thought.durationMs >= 1000
                ? spanOf(Duration(milliseconds: thought.durationMs))
                : null,
          ),
      ],
      open: open,
      onToggle: () => onDisclose?.call(keyId, !open),
    );
  }

  Widget _toolCall(
    WireTool tool,
    WireCall call,
    int index,
    String needle,
    bool full,
    bool selected,
  ) {
    final key = _callKey(nodeId, call, index);
    final output = _callOutput(call);
    final hasOutput = output.trim().isNotEmpty;
    final found = needle.isNotEmpty && output.toLowerCase().contains(needle);
    final shown = hasOutput && (full || view.openChoice(key) == true || found);
    final canToggle = hasOutput && !full && !found && onDisclose != null;
    final inspect = onOpen;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        ToolRow(
          verb: tool.verb ?? tool.display,
          target: call.target ?? call.summaryLine ?? call.summary ?? '',
          result: _result(call),
          outcome: _outcome(call),
          selected: selected,
          expanded: canToggle ? shown : null,
          showStatus: true,
          onTap: canToggle
              ? () => onDisclose!(key, !shown)
              : inspect == null
              ? null
              : () => inspect(nodeId),
        ),
        if (shown)
          Padding(
            padding: const EdgeInsets.only(left: Sizes.row, bottom: Space.s6),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                OutputBlock(text: output, truncated: call.truncated ?? false),
                if (canToggle && inspect != null)
                  Btn('Inspect call', onTap: () => inspect(nodeId)),
              ],
            ),
          ),
      ],
    );
  }

  /// The agent's prose, with its links followed where the conversation says
  /// what they open.
  static Widget prose(String text, TranscriptLinks? links) => links == null
      ? Narration(text: text)
      : Narration(text: links.mark(text), linkFor: links.open);

  /// What started a turn: the person's words, or — for a factory worker's
  /// prompt and any long one — a card that never reads as theirs.
  Widget _prompt(BuildContext context, String content, int? at) {
    final job = this.job;
    final conversation = layout == TranscriptLayout.conversation;
    if (job == null && (conversation || !isLongPrompt(content))) {
      return TurnPrompt(
        text: content,
        speaker: conversation
            ? null
            : worker
            ? 'Task'
            : 'You',
        at: _transcriptTime(at),
      );
    }
    final open = view.openChoice(promptKey(nodeId)) ?? false;
    final openChanges = onOpenChanges;
    void read(String title, String text) => unawaited(
      Sheet.show<void>(
        context,
        Sheet(
          title: title,
          actions: [Btn('Close', onTap: () => Navigator.maybePop(context))],
          child: Narration(text: text),
        ),
      ),
    );
    final card = TaskCard(
      title: job?.title,
      summary: job?.sentence,
      excerpt: firstParagraph(content),
      body: content,
      open: open,
      onToggle: () => onDisclose?.call(promptKey(nodeId), !open),
      links: [
        if (job != null && job.plan.trim().isNotEmpty)
          LabelLink('Plan', onTap: () => read('Plan', job.plan)),
        if (job != null && job.spec.trim().isNotEmpty)
          LabelLink('Spec', onTap: () => read('Spec', job.spec)),
        if (job != null && openChanges != null)
          LabelLink(
            'Changes to review',
            onTap: () => openChanges(job.host, job.itemID),
          ),
      ],
    );
    if (conversation) return card;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        TranscriptSpeaker(worker ? 'Task' : 'You', at: _transcriptTime(at)),
        card,
      ],
    );
  }

  /// The kind with its first letter in capitals: a notice's leading word.
  static String _capitalize(String text) =>
      text.isEmpty ? text : '${text[0].toUpperCase()}${text.substring(1)}';

  /// A step's duration, as the header prints it: seconds under a minute, then
  /// minutes and seconds.
  static String? took(WireStep step) {
    final start = step.startedAt;
    final end = step.endedAt;
    if (start == null || end == null || end <= start) return null;
    final seconds = (end - start) ~/ 1000;
    if (seconds < 60) return '${seconds}s';
    return '${seconds ~/ 60}m ${(seconds % 60).toString().padLeft(2, '0')}s';
  }

  static String? _result(WireCall call) {
    // A user interruption is drawn neutrally: not the error it would carry
    // as a failure.
    if (_isInterruptedReason(call.killedReason)) return 'interrupted';
    if ((call.error ?? '').isNotEmpty) return call.error;
    if (call.exitCode != null) return 'exit ${call.exitCode}';
    if ((call.diffStat ?? '').isNotEmpty) return call.diffStat;
    if ((call.summaryLine ?? '').isNotEmpty) return call.summaryLine;
    if ((call.summary ?? '').isNotEmpty) return call.summary;
    if ((call.files ?? const <String>[]).isNotEmpty) {
      final count = call.files!.length;
      return '$count ${count == 1 ? 'file' : 'files'}';
    }
    return null;
  }

  static ToolOutcome _outcome(WireCall call) {
    if (_isInterruptedReason(call.killedReason)) return ToolOutcome.ok;
    if ((call.failed ?? false) || (call.error ?? '').isNotEmpty) {
      return ToolOutcome.failed;
    }
    return ToolOutcome.ok;
  }
}

/// Registers its build context so the view can reveal a selected row without a
/// GlobalKey moving elements in the lazy list.
class _RowAnchor extends StatefulWidget {
  const _RowAnchor({
    required this.id,
    required this.targets,
    required this.child,
  });

  final String id;
  final Map<String, BuildContext> targets;
  final Widget child;

  @override
  State<_RowAnchor> createState() => _RowAnchorState();
}

class _RowAnchorState extends State<_RowAnchor> {
  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    widget.targets[widget.id] = context;
  }

  @override
  void didUpdateWidget(_RowAnchor old) {
    super.didUpdateWidget(old);
    if (old.id != widget.id) {
      if (widget.targets[old.id] == context) widget.targets.remove(old.id);
      widget.targets[widget.id] = context;
    }
  }

  @override
  void dispose() {
    if (widget.targets[widget.id] == context) widget.targets.remove(widget.id);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

/// Whether a tool call was interrupted by the user rather than failing.
bool _isInterruptedReason(String? reason) {
  final text = (reason ?? '').trim().toLowerCase();
  return text == 'user' ||
      text == 'interrupted' ||
      text == 'cancelled' ||
      text == 'canceled' ||
      text == 'steer' ||
      text == 'steered';
}

/// Whether a completion is a user interruption, not a failure.
bool _completionInterrupted(WireCompletion completion) {
  final outcome = completion.outcome.trim().toLowerCase();
  if (outcome == 'cancelled' ||
      outcome == 'canceled' ||
      outcome == 'interrupted' ||
      outcome == 'stopped' ||
      outcome == 'aborted') {
    return true;
  }
  return _isInterruptedReason(completion.stopCause);
}

/// [content] with its rollback loss line first, when it reports one, so the
/// loss of rollback protection stays visible on the notice's first line.
String _rollbackFirst(String content) {
  final lines = [
    for (final line in content.split(RegExp(r'\r\n|\r|\n')))
      if (line.trim().isNotEmpty) line.trim(),
  ];
  if (lines.length < 2) return content;
  final loss = lines.where((line) {
    final lower = line.toLowerCase();
    return lower.contains('rollback') &&
        (lower.contains('not recorded') ||
            lower.contains('no rollback') ||
            lower.contains('without') ||
            lower.contains('cannot undo') ||
            lower.contains('failed'));
  }).firstOrNull;
  if (loss == null || lines.first == loss) return content;
  return [
    loss,
    for (final line in lines)
      if (line != loss) line,
  ].join('\n');
}

/// A factory review's answer: its result made from the recorded findings, one
/// row for each, and the written review folded under them (studio-transcripts
/// T16).
class _ReviewAnswer extends StatelessWidget {
  const _ReviewAnswer({
    required this.findings,
    required this.open,
    required this.onToggle,
    required this.written,
  });

  final List<JobFinding> findings;
  final bool open;
  final VoidCallback onToggle;
  final Widget written;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(findingsHeading(findings), style: e.heading),
          const SizedBox(height: Space.s8),
          for (final finding in findings)
            FindingRow(
              title: finding.title,
              severity: finding.severity,
              detail: finding.detail,
              file: finding.file,
            ),
          const SizedBox(height: Space.s12),
          WorkLine(words: 'The written review', open: open, onTap: onToggle),
          if (open) written,
        ],
      ),
    );
  }
}

/// A compact child link that opens the subagent a tool row started.
class _SubagentLink extends StatelessWidget {
  const _SubagentLink({required this.id, required this.onOpen});

  final int id;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(left: Sizes.row, bottom: Space.s4),
      child: Align(
        alignment: Alignment.centerLeft,
        child: Tip(
          message: 'Open this subagent’s transcript',
          child: Btn('Subagent #$id', icon: Glyphs.arrow_right, onTap: onOpen),
        ),
      ),
    );
  }
}

/// A turn the daemon started because work items asked something
/// (marshal-threads T31): one line in place of a prompt, which opens to what
/// was asked. It is never drawn as the person's words.
class _WakeUp extends StatelessWidget {
  const _WakeUp({required this.wake, required this.open, required this.onTap});

  final ThreadWake wake;
  final bool open;
  final ValueChanged<bool> onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        WorkLine(words: wake.words, open: open, onTap: () => onTap(!open)),
        if (open)
          for (final each in wake.asked)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s8),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(each.title, style: e.small.tint(e.fg)),
                  if (each.words.isNotEmpty)
                    Text(each.words, style: e.small.tint(e.muted)),
                ],
              ),
            ),
      ],
    );
  }
}

/// One activity group, expanded in place by a tap: its compact summary and
/// its exact calls and results beneath it.
class _GroupRow extends StatelessWidget {
  const _GroupRow({
    required this.group,
    required this.store,
    required this.selected,
    required this.expanded,
    required this.onToggle,
    this.onOpenSubagent,
  });

  final ActivityGroup group;
  final StackStore store;
  final bool selected;
  final bool expanded;
  final VoidCallback onToggle;
  final void Function(int subagentId)? onOpenSubagent;

  @override
  Widget build(BuildContext context) {
    final first = store.node(group.firstId)?.tool;
    final verb = switch (group.kind) {
      ActivityKind.reads => first?.verb ?? 'read',
      ActivityKind.searches => first?.verb ?? 'search',
      ActivityKind.commands => first?.verb ?? 'shell',
      ActivityKind.launches => first?.verb ?? 'launch',
      _ => first?.verb ?? 'tool',
    };
    final target = _target();
    final result = '×${group.count}';
    final row = ToolRow(
      verb: verb,
      target: target,
      result: result,
      outcome: group.failure ? ToolOutcome.failed : ToolOutcome.ok,
      selected: selected,
      expanded: expanded,
      showStatus: true,
      onTap: onToggle,
    );
    final link =
        group.kind == ActivityKind.launches &&
            group.childIds.length == 1 &&
            onOpenSubagent != null
        ? _SubagentLink(
            id: group.childIds.first,
            onOpen: () => onOpenSubagent!(group.childIds.first),
          )
        : const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s4),
      child: Tip(
        message: expanded ? 'Collapse this activity' : activitySummary(group),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [row, link],
        ),
      ),
    );
  }

  /// The group's target: the first call's target, or the child ID a launch
  /// names.
  String _target() {
    if (group.kind == ActivityKind.launches && group.childIds.isNotEmpty) {
      return 'subagent #${group.childIds.join(', ')}';
    }
    for (final id in group.ids) {
      final tool = store.node(id)?.tool;
      for (final call in tool?.calls ?? const <WireCall>[]) {
        final target = call.target ?? call.summaryLine ?? call.summary ?? '';
        if (target.trim().isNotEmpty) return target;
      }
    }
    return activitySummary(group);
  }
}

/// One collapsed diagnostic group: its first occurrence, its count and its
/// occurrence details, with the rollback loss on the first line and the
/// recovery guidance kept.
class _DiagnosticRow extends StatelessWidget {
  const _DiagnosticRow({required this.group, required this.store});

  final ActivityGroup group;
  final StackStore store;

  @override
  Widget build(BuildContext context) {
    final contents = <String>[];
    for (final id in group.ids) {
      final node = store.node(id);
      final message = node?.message?.content;
      if (message != null && message.trim().isNotEmpty) {
        contents.add(message.trim());
        continue;
      }
      final event = node?.runEvent;
      if (event != null) {
        final head = [
          event.kind,
          if ((event.title ?? '').isNotEmpty) event.title!,
          if ((event.detail ?? '').isNotEmpty) event.detail!,
        ].join(' · ');
        final body = [
          head,
          if ((event.body ?? '').isNotEmpty) event.body!,
        ].join('\n');
        contents.add(body);
      }
    }
    if (contents.isEmpty) return const SizedBox.shrink();
    final firstContent = _rollbackFirst(contents.first);
    final firstLine = _firstLine(firstContent);
    final first = group.rollbackLoss && group.rollbackLine.isNotEmpty
        ? group.rollbackLine
        : firstLine;
    final rest = <String>[];
    if (group.count > 1) {
      rest.add('${group.count} occurrences');
    }
    final seenFirst = _originalFirstLine(firstContent);
    for (final content in contents) {
      for (final line in content.split(RegExp(r'\r\n|\r|\n'))) {
        final trimmed = line.trim();
        if (trimmed.isEmpty) continue;
        if (trimmed == first || trimmed == seenFirst) continue;
        rest.add(trimmed);
      }
    }
    if (group.recovery.isNotEmpty && !rest.contains(group.recovery)) {
      rest.add(group.recovery);
    }
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s4),
      child: Notice(text: [first, ...rest].join('\n')),
    );
  }

  static String _firstLine(String content) {
    for (final line in content.split(RegExp(r'\r\n|\r|\n'))) {
      final trimmed = line.trim();
      if (trimmed.isNotEmpty) return trimmed;
    }
    return '';
  }

  // The first line before moving the rollback loss to the front, so it is not
  // repeated in the rest.
  static String _originalFirstLine(String content) {
    final original = [
      for (final line in content.split(RegExp(r'\r\n|\r|\n')))
        if (line.trim().isNotEmpty) line.trim(),
    ];
    if (original.isEmpty) return '';
    return original.first;
  }
}

/// The transcript's find bar (design.md D4): what the person searches for,
/// how many matches the query has and the way through them and out.
///
/// It reads the source nodes' text rather than the drawn rows, so folded
/// content is searched too. Typing never moves the list — searching never
/// steals the scroll — and only the previous and next controls reveal a
/// match.
class _FindBar extends StatefulWidget {
  const _FindBar({
    required this.view,
    required this.matches,
    required this.onClose,
  });

  final ThreadViewState view;

  /// How many matches the query found, as the transcript counted them.
  final int matches;

  /// Cancels the find, which puts the reading place back where it was
  /// before the search opened.
  final VoidCallback onClose;

  @override
  State<_FindBar> createState() => _FindBarState();
}

class _FindBarState extends State<_FindBar> {
  final _text = TextEditingController();

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final query = widget.view.findQuery;
    final matches = widget.matches;
    final words = query.trim().isEmpty
        ? ''
        : matches == 0
        ? 'No matches'
        : '${widget.view.findIndex + 1} of $matches';
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s8,
        Layout.pageSide,
        Space.s4,
      ),
      child: Row(
        children: [
          Expanded(
            child: Field(
              label: 'Find in the transcript',
              controller: _text,
              hint: 'Search the transcript',
              onChanged: (value) => widget.view.findQuery = value,
              onSubmitted: (_) => widget.view.nextMatch(),
            ),
          ),
          if (words.isNotEmpty) ...[
            const SizedBox(width: Space.s8),
            Text(words, style: e.monoSmall.tint(e.muted)),
          ],
          const SizedBox(width: Space.s8),
          IconBtn(
            Glyphs.chevron_up,
            tooltip: 'Previous match',
            onTap: widget.view.previousMatch,
          ),
          IconBtn(
            Glyphs.chevron_down,
            tooltip: 'Next match',
            onTap: widget.view.nextMatch,
          ),
          IconBtn(
            Glyphs.xmark,
            tooltip: 'Close the find',
            onTap: widget.onClose,
          ),
        ],
      ),
    );
  }
}

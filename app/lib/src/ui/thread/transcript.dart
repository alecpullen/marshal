import 'dart:async';

import '../../model/age.dart';
import '../../model/inbox_model.dart' as model;
import '../../model/place.dart';
import '../../model/selection.dart';
import '../../model/stack_store.dart';
import '../../model/thread_view_state.dart';
import '../../model/transcript_activity.dart';
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import 'selection_layer.dart';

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

/// The place [nodeId] holds among its parent's children whose kind is `step`:
/// 1 for the first step, 2 for the second, whatever rows the tree puts between
/// them.
///
/// A step is numbered among steps, never among the rows drawn before it, so
/// the prompt above it does not make the first one read 2. The parent is found
/// by walking the same tree [flattenRows] walks: the store exposes the roots,
/// a node by id and its children, and no parent link, so the walk is what
/// keeps this true of the tree the rows were drawn from rather than of a
/// `parent` field that could disagree with it. A node it cannot place — one
/// the tree does not hold, or one that is not a step — is 0 rather than an
/// error: a row draws on whatever tree it is handed.
int stepOrdinal(StackStore store, String nodeId) {
  if (store.node(nodeId)?.kind != 'step') return 0;
  // A step at the top of the tree is placed among the roots.
  var siblings = store.roots;
  if (!siblings.contains(nodeId)) {
    siblings = const <String>[];
    final stack = <String>[...store.roots];
    final seen = <String>{};
    while (stack.isNotEmpty) {
      final id = stack.removeLast();
      if (!seen.add(id)) continue;
      final children = store.node(id)?.children ?? const <String>[];
      if (children.contains(nodeId)) {
        siblings = children;
        break;
      }
      stack.addAll(children);
    }
  }
  var ordinal = 0;
  for (final id in siblings) {
    if (store.node(id)?.kind == 'step') ordinal++;
    if (id == nodeId) break;
  }
  return ordinal;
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
  TranscriptLandmark.fileChange => _isFileChange(node),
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

/// Whether [node] changed a file: a call that wrote, edited, patched, moved
/// or deleted one.
bool _isFileChange(WireNode node) {
  final tool = node.tool;
  if (tool == null) return false;
  final name = tool.name.trim().toLowerCase();
  final verb = (tool.verb ?? '').trim().toLowerCase();
  const writing = <String>{
    'write',
    'edit',
    'patch',
    'create',
    'delete',
    'remove',
    'move',
    'apply',
  };
  if (writing.contains(verb)) return true;
  if (name == 'file.write' ||
      name == 'file.edit' ||
      name == 'file.write_patch' ||
      name == 'file.delete' ||
      name == 'file.move') {
    return true;
  }
  return name.endsWith('.write') ||
      name.endsWith('.edit') ||
      name.endsWith('.patch') ||
      name.endsWith('.delete');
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
  return true;
}

/// The transcript (design-system.md §5): a lazily built list over the store's
/// tree, drawing each node with the row for its kind at the view's density.
///
/// It follows the live end while the user is at the end. Scrolling up stops
/// following and shows one "Jump to live" control carrying the live headline;
/// returning to the end, or taking that control, resumes (decision 6).
class Transcript extends StatefulWidget {
  const Transcript({
    super.key,
    required this.store,
    required this.view,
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
    this.links,
    this.flush = false,
  });

  /// The session's tree.
  final StackStore store;

  /// The user's choices: density, folds, cursor, and whether it follows.
  final ThreadViewState view;

  /// The text selection across the transcript. Null gives this transcript its
  /// own, which it disposes with itself.
  final TranscriptSelection? selection;

  /// The asks waiting in this thread, pinned at the step that raised each
  /// (spec decision 9).
  final List<model.Ask> asks;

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

  /// How links in the agent's prose are found and followed. Null draws them as
  /// words, as every thread does.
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
  final _controller = ScrollController();
  final _listKey = GlobalKey(debugLabel: 'transcript');
  late final TranscriptSelection _selection =
      widget.selection ?? TranscriptSelection(textOf: widget.store.plainText);
  List<TranscriptRow> _rows = const [];
  List<ActivityGroup> _groups = const [];
  final _depthOf = <String, int>{};
  final _rowContexts = <String, BuildContext>{};
  Density _lastDensity = Density.comfortable;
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
    _rows = flattenRows(widget.store, widget.view);
    _depthOf
      ..clear()
      ..addEntries([for (final row in _rows) MapEntry(row.id, row.depth)]);
    _groups = projectActivity(widget.store, [for (final row in _rows) row.id]);
    _turnFor.clear();
    if (widget.turnFooter == null) return;
    void own(String id, String turn) {
      _turnFor[id] = turn;
      for (final child in widget.store.node(id)?.children ?? const <String>[]) {
        own(child, turn);
      }
    }

    for (final root in widget.store.roots) {
      own(root, root);
    }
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
          final target = (pixels + delta).clamp(0.0, position.maxScrollExtent);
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
    widget.store.addListener(_onStore);
    widget.view.addListener(_onView);
    _controller.addListener(_onScroll);
    _lastDensity = widget.view.density;
    _lastCursor = widget.view.cursor;
    _lastFindOpen = widget.view.findOpen;
    _lastFindQuery = widget.view.findQuery;
    _lastFindIndex = widget.view.findIndex;
    _lastFindStep = widget.view.findStep;
    _lastGeneration = widget.store.generation;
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
    }
    if (widget.view.following) {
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
      _recompute();
    }
    // What a caller draws after a turn arrives without a row of its own, so a
    // person at the live end is kept there.
    if (widget.view.following &&
        (widget.turnFooter != null || widget.tail != null)) {
      _followSoon();
    }
  }

  @override
  void dispose() {
    widget.store.removeListener(_onStore);
    widget.view.removeListener(_onView);
    _controller.dispose();
    if (widget.selection == null) _selection.dispose();
    super.dispose();
  }

  void _onStore() {
    final before = _rows.length;
    // A snapshot the bridge read again is a whole tree, not events the
    // session appended, so it is counted as seen and never as new
    // (design.md D4).
    final generation = widget.store.generation;
    final replay = generation != _lastGeneration;
    _lastGeneration = generation;
    _recompute();
    final grew = _rows.length != before;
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

  void _onView() {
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
      final items = _items();
      final index = items.indexWhere(
        (item) =>
            item.nodeId == nodeId ||
            (item.group?.ids.contains(nodeId) ?? false),
      );
      if (index < 0 || !_controller.hasClients) return;
      final position = _controller.position;
      if (!position.hasContentDimensions || position.maxScrollExtent <= 0) {
        return;
      }
      if (items.length < 2) return;
      final target = position.maxScrollExtent * index / (items.length - 1);
      _controller.jumpTo(target.clamp(0.0, position.maxScrollExtent));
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
        final items = _items();
        final index = items.indexWhere(
          (item) =>
              item.nodeId == anchor.nodeId ||
              (item.group?.ids.contains(anchor.nodeId) ?? false),
        );
        if (index < 0 || items.length < 2) return;
        if (position.maxScrollExtent <= 0) return;
        final target = position.maxScrollExtent * index / (items.length - 1);
        _controller.jumpTo(target.clamp(0.0, position.maxScrollExtent));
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
            0.0,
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
        0.0,
        position.maxScrollExtent,
      );
      if ((target - position.pixels).abs() > 0.5) _controller.jumpTo(target);
    });
  }

  /// Takes the view to the end after the frame that made it longer.
  void _followSoon() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !_controller.hasClients) return;
      _controller.jumpTo(_controller.position.maxScrollExtent);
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
      _controller.jumpTo(offset.clamp(0.0, position.maxScrollExtent));
    });
  }

  /// The distance from the end within which the view still counts as at it.
  static const _endSlop = Sizes.touch;

  bool _atEnd(ScrollPosition position) =>
      !position.hasContentDimensions ||
      position.maxScrollExtent - position.pixels <= _endSlop;

  void _onScroll() {
    if (!_controller.hasClients) return;
    final position = _controller.position;
    final atEnd = _atEnd(position);
    // The place remembers where it was scrolled to even while following: a
    // person who then opens a child and comes Back returns to the same place
    // rather than the top.
    widget.view.rememberScroll(position.pixels);
    if (atEnd == widget.view.following) return;
    widget.view.following = atEnd;
    // Returning to the live end is reading the live end: nothing the
    // session appended there is unseen.
    if (atEnd) widget.view.clearUnseen();
  }

  /// The asks pinned after one row: those whose step is this row, and — after
  /// the last row — those whose request named no step, or a step this tree
  /// does not hold (a folded or pruned row cannot strand a pending ask).
  List<model.Ask> _asksFor(String rowId, bool last) {
    final now = widget.now ?? DateTime.now();
    final held = <String>{};
    for (final row in _rows) {
      final at = row.id.lastIndexOf('step:');
      if (at >= 0) held.add(row.id.substring(at + 'step:'.length));
    }
    return [
      for (final ask in widget.asks)
        if (ask.kind != model.AskKind.budgetPaused &&
            ((ask.step != null && rowId.endsWith('step:${ask.step}')) ||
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
    for (final row in _rows.reversed) {
      final step = widget.store.node(row.id)?.step;
      if (step != null) return step.headline;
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
    widget.view.following = true;
    if (_controller.hasClients) {
      _controller.jumpTo(_controller.position.maxScrollExtent);
      _lastPixels = _controller.position.pixels;
    }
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
    return Column(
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
        if (widget.view.findOpen)
          _FindBar(
            view: widget.view,
            matches: matches.length,
            onClose: widget.view.closeFind,
          ),
        if (!following && _rows.isNotEmpty)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: Space.s4),
            child: Btn(_jumpLabel, icon: Glyphs.arrow_down, onTap: _jumpToLive),
          ),
        Expanded(
          child: SelectionLayer(
            selection: _selection,
            store: widget.store,
            order: [for (final row in _rows) row.id],
            controller: _controller,
            child: _rows.isEmpty
                ? _asksAlone()
                : Builder(
                    builder: (context) {
                      final items = _items();
                      return ListView.builder(
                        key: _listKey,
                        controller: _controller,
                        padding: const EdgeInsets.symmetric(
                          horizontal: Layout.pageSide,
                          vertical: Space.s12,
                        ),
                        itemCount: items.length,
                        itemBuilder: (context, index) {
                          final item = items[index];
                          final last = index == items.length - 1;
                          final pinned = _asksFor(item.lastId, last);
                          final turn = _turnOf(item);
                          // A turn's footer follows its last drawn row, which
                          // is the one before the next turn's first.
                          final closes =
                              last || _turnOf(items[index + 1]) != turn;
                          final footer = turn == null || !closes
                              ? null
                              : widget.turnFooter?.call(context, turn);
                          return Align(
                            alignment: Alignment.topCenter,
                            child: ConstrainedBox(
                              constraints: const BoxConstraints(
                                maxWidth: Layout.reading,
                              ),
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.stretch,
                                children: [
                                  _itemWidget(item),
                                  for (final ask in pinned)
                                    _PinnedAsk(
                                      ask: ask,
                                      now: widget.now,
                                      onAnswer: widget.onAnswer,
                                    ),
                                  ?footer,
                                  if (last) ?widget.tail,
                                ],
                              ),
                            ),
                          );
                        },
                      );
                    },
                  ),
          ),
        ),
      ],
    );
  }

  /// The turn each drawn row belongs to.
  final _turnFor = <String, String>{};

  String? _turnOf(_ViewItem item) => _turnFor[item.lastId];

  /// The display items a mode draws, in order.
  ///
  /// Detailed draws every source node on its own. Conversation keeps the
  /// messages, outcomes, approvals, risks and diagnostics and leaves routine
  /// activity out. Activity shows activity in collapsible groups. The group
  /// holding the selected node stays expanded, so the selection remains
  /// visible in every mode.
  List<_ViewItem> _items() {
    final mode = widget.view.density;
    final cursor = widget.view.cursor;
    if (mode == Density.full) {
      return [for (final row in _rows) _ViewItem.node(row.id)];
    }
    final items = <_ViewItem>[];
    for (final group in _groups) {
      if (group.kind == ActivityKind.diagnostics) {
        items.add(_ViewItem.group(group));
        continue;
      }
      if (group.isGrouped || group.count > 1) {
        final hasCursor = cursor != null && group.ids.contains(cursor);
        if (mode == Density.outline &&
            !_conversationGroupVisible(group, hasCursor)) {
          continue;
        }
        final expanded = widget.view.groupExpanded(group.firstId);
        items.add(_ViewItem.group(group, expanded: expanded));
        continue;
      }
      final node = widget.store.node(group.firstId);
      if (node == null) continue;
      if (mode == Density.outline &&
          !_conversationNodeVisible(node, group.firstId == cursor)) {
        continue;
      }
      items.add(_ViewItem.node(group.firstId));
    }
    return items;
  }

  /// Whether a grouped tool activity belongs in Conversation: only an
  /// approval, a risk, a failure needing action, a pending request or a
  /// selected group stays.
  bool _conversationGroupVisible(ActivityGroup group, bool selected) {
    if (selected) return true;
    return group.approval ||
        group.risk ||
        group.failure ||
        group.pending ||
        group.interrupted;
  }

  /// Whether a single node belongs in Conversation.
  bool _conversationNodeVisible(WireNode node, bool selected) {
    if (selected) return true;
    switch (node.kind) {
      case 'message':
      case 'final':
      case 'step':
      case 'completion':
      case 'runEvent':
      case 'plan':
        return true;
      case 'tool':
        return _conversationToolVisible(node, selected);
      default:
        // Thinking and the receipt's timing are technical, so Conversation
        // leaves them out.
        return false;
    }
  }

  bool _conversationToolVisible(WireNode node, bool selected) {
    if (selected) return true;
    final tool = node.tool;
    if (tool == null) return false;
    if (tool.running != null) return true;
    for (final call in tool.calls ?? const <WireCall>[]) {
      if (call.failed == true) return true;
      if ((call.error ?? '').trim().isNotEmpty &&
          !_isInterruptedReason(call.killedReason)) {
        return true;
      }
      if (call.exitCode != null && call.exitCode != 0) return true;
      final risk = (call.risk ?? '').trim().toLowerCase();
      if (risk == 'destructive' || risk == 'environment') return true;
      final approval = (call.approval ?? '').trim().toLowerCase();
      if (approval.isNotEmpty && approval != 'not_required') {
        return true;
      }
      if (_isInterruptedReason(call.killedReason)) return true;
    }
    return false;
  }

  /// One item's widget: a single node, an in-place expanded group, or a
  /// compact group row.
  Widget _itemWidget(_ViewItem item) {
    final mode = widget.view.density;
    Widget wrap(Widget child) =>
        _RowAnchor(id: item.firstId, targets: _rowContexts, child: child);
    if (item.nodeId != null) {
      final id = item.nodeId!;
      return wrap(
        _withAccessory(
          [id],
          SelectableRow(
            nodeId: id,
            child: _Row(
              nodeId: id,
              depth: widget.flush ? 0 : _depthOf[id] ?? 0,
              turnHeader: widget.turnHeader,
              links: widget.links,
              store: widget.store,
              view: widget.view,
              density: mode,
              onOpen: widget.onOpenNode,
              onOpenSubagent: widget.onOpenSubagent,
            ),
          ),
        ),
      );
    }
    final group = item.group!;
    if (group.kind == ActivityKind.diagnostics) {
      return wrap(
        SelectableRow(
          nodeId: group.firstId,
          child: _DiagnosticRow(group: group, store: widget.store),
        ),
      );
    }
    final selected =
        widget.view.cursor != null && group.ids.contains(widget.view.cursor);
    void toggle() => widget.view.toggleGroup(group.firstId);
    final summary = _GroupRow(
      group: group,
      store: widget.store,
      selected: selected,
      expanded: item.expanded,
      onToggle: toggle,
      onOpenSubagent: widget.onOpenSubagent,
    );
    if (!item.expanded) {
      // A card attached to a row inside a folded group is still drawn, above
      // the group row, so folding never hides evidence a card resolved.
      return wrap(
        _withAccessory(
          group.ids,
          SelectableRow(nodeId: group.firstId, child: summary),
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        summary,
        for (final id in group.ids)
          _RowAnchor(
            id: id,
            targets: _rowContexts,
            child: SelectableRow(
              nodeId: id,
              child: _withAccessory(
                [id],
                _Row(
                  nodeId: id,
                  depth: widget.flush ? 0 : _depthOf[id] ?? 0,
                  links: widget.links,
                  store: widget.store,
                  view: widget.view,
                  density: Density.comfortable,
                  onOpen: widget.onOpenNode,
                  onOpenSubagent: widget.onOpenSubagent,
                ),
              ),
            ),
          ),
      ],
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
  /// offers what is waiting on the person.
  Widget _asksAlone() {
    final asks = _allAsks;
    final tail = widget.tail;
    return ListView.builder(
      key: _listKey,
      controller: _controller,
      padding: const EdgeInsets.symmetric(
        horizontal: Layout.pageSide,
        vertical: Space.s12,
      ),
      itemCount: asks.length + (tail == null ? 0 : 1),
      itemBuilder: (context, index) {
        if (index == asks.length) {
          return Align(
            alignment: Alignment.topCenter,
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.reading),
              child: SizedBox(width: double.infinity, child: tail),
            ),
          );
        }
        final ask = asks[index];
        return Align(
          alignment: Alignment.topCenter,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: Layout.reading),
            child: _PinnedAsk(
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
              'Marshal is coordinating this thread’s work.',
              style: e.small.tint(e.muted),
            )
          else
            Text(
              'Marshal is coordinating this thread’s work in “${handoff.name}”.',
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
      parts.add('thread: ${row.threadTitle.trim()}');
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
  const _PinnedAsk({required this.ask, this.now, this.onAnswer});

  final model.Ask ask;
  final DateTime? now;
  final AnswerAsk? onAnswer;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(left: Sizes.row, bottom: Space.s12),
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
      ),
    );
  }
}

/// One row, drawn by the node's kind at the view's density.
class _Row extends StatelessWidget {
  const _Row({
    required this.nodeId,
    required this.depth,
    required this.store,
    required this.view,
    this.density = Density.comfortable,
    this.onOpen,
    this.onOpenSubagent,
    this.turnHeader,
    this.links,
  });

  final Widget? Function(BuildContext context, WireNode prompt)? turnHeader;
  final TranscriptLinks? links;
  final String nodeId;
  final int depth;
  final StackStore store;
  final ThreadViewState view;
  final Density density;
  final void Function(String nodeId)? onOpen;
  final void Function(int subagentId)? onOpenSubagent;

  @override
  Widget build(BuildContext context) {
    final node = store.node(nodeId);
    if (node == null) return const SizedBox.shrink();
    final compact = density == Density.outline;
    final full = density == Density.full;
    final selected = view.cursor == nodeId;
    final pad = Padding(
      padding: const EdgeInsets.only(bottom: Space.s4),
      child: _body(
        context,
        node,
        compact: compact,
        full: full,
        selected: selected,
      ),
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
    required bool compact,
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
            return _SteeringRow(text: message.content);
          }
          return turnHeader?.call(context, node) ??
              TurnPrompt(text: message.content);
        }
        // A system message is the harness speaking: a snapshot warning, a
        // rollback, a compaction. Drawn as narration it would read as the
        // agent's own words (design-system.md §5), and the rollback loss
        // stays visible on its first line even when repeated warnings
        // collapse.
        if (message.role == 'system') {
          if (compact && (message.content.trim().isEmpty)) {
            return const SizedBox.shrink();
          }
          return Notice(text: _rollbackFirst(message.content));
        }
        if (message.content.trim().isEmpty) return const SizedBox.shrink();
        return _prose(message.content);
      case 'step':
        final step = node.step;
        if (step == null) return const SizedBox.shrink();
        final headline = step.headline.trim();
        final rest = (step.rest ?? '').trim();
        // A headless beat draws its rows on their own, with no prominent
        // empty numbered row.
        if (headline.isEmpty && rest.isEmpty) {
          return const SizedBox.shrink();
        }
        if (compact) {
          // Conversation draws the beat's prose in regular body type rather
          // than a prominent numbered row.
          return _prose([headline, if (rest.isNotEmpty) rest].join('\n\n'));
        }
        final foldable = (node.children ?? const <String>[]).isNotEmpty;
        return StepHeader(
          number: '${stepOrdinal(store, nodeId)}',
          headline: step.headline,
          took: _took(step),
          live: node.live ?? false,
          foldable: foldable,
          folded: view.folded(nodeId),
          onTap: foldable
              ? () => view.toggleFold(nodeId)
              : (onOpen == null ? null : () => onOpen!(nodeId)),
        );
      case 'tool':
        final tool = node.tool;
        if (tool == null) return const SizedBox.shrink();
        if (compact && !_toolConversationVisible(node, selected)) {
          return const SizedBox.shrink();
        }
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final call in tool.calls ?? const <WireCall>[])
              ToolRow(
                verb: tool.verb ?? tool.display,
                target: call.target ?? call.summaryLine ?? call.summary ?? '',
                result: _result(call),
                outcome: _outcome(call),
                selected: selected,
                onTap: onOpen == null ? null : () => onOpen!(nodeId),
              ),
            // The row that started a subagent opens it (agent control,
            // decision 1) through a compact child link rather than a
            // generic Open card. A row with no callback goes nowhere
            // rather than offering a control that cannot work.
            if ((tool.subagentID ?? 0) > 0 && onOpenSubagent != null)
              _SubagentLink(
                id: tool.subagentID!,
                onOpen: () => onOpenSubagent!(tool.subagentID!),
              ),
            for (final call
                in full
                    ? (tool.calls ?? const <WireCall>[])
                    : const <WireCall>[])
              if ((call.output ?? '').isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(
                    left: Sizes.row,
                    bottom: Space.s6,
                  ),
                  child: OutputBlock(
                    text: call.output!,
                    truncated: call.truncated ?? false,
                  ),
                ),
            if (tool.running != null)
              LiveRow(
                headline:
                    '${tool.verb ?? tool.display} ${tool.running!.subject ?? tool.running!.target ?? ''}'
                        .trim(),
                detail: tool.running!.output,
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
        if (thinking == null || compact) return const SizedBox.shrink();
        // Thinking names itself on its first line and starts folded, so it
        // never reads as the agent's reply (design-system.md §5).
        return Notice(text: 'Thinking\n${thinking.text}');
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
          failed: false,
        );
      case 'receipt':
        final receipt = node.receipt;
        if (receipt == null || compact) return const SizedBox.shrink();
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
        if (text.isEmpty || compact) return const SizedBox.shrink();
        return _prose(text);
    }
  }

  /// The agent's prose, with its links followed where the conversation says
  /// what they open.
  Widget _prose(String text) {
    final links = this.links;
    return links == null
        ? Narration(text: text)
        : Narration(text: links.mark(text), linkFor: links.open);
  }

  /// The kind with its first letter in capitals: a notice's leading word.
  static String _capitalize(String text) =>
      text.isEmpty ? text : '${text[0].toUpperCase()}${text.substring(1)}';

  /// A step's duration, as the header prints it: seconds under a minute, then
  /// minutes and seconds.
  static String? _took(WireStep step) {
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

  /// Whether a single tool node belongs in Conversation: only a pending
  /// request, a failure, an approval, a risk or a user interruption stays.
  bool _toolConversationVisible(WireNode node, bool selected) {
    if (selected) return true;
    final tool = node.tool;
    if (tool == null) return false;
    if (tool.running != null) return true;
    for (final call in tool.calls ?? const <WireCall>[]) {
      if (call.failed == true) return true;
      if ((call.error ?? '').trim().isNotEmpty &&
          !_isInterruptedReason(call.killedReason)) {
        return true;
      }
      if (call.exitCode != null && call.exitCode != 0) return true;
      final risk = (call.risk ?? '').trim().toLowerCase();
      if (risk == 'destructive' || risk == 'environment') return true;
      final approval = (call.approval ?? '').trim().toLowerCase();
      if (approval.isNotEmpty && approval != 'not_required') return true;
      if (_isInterruptedReason(call.killedReason)) return true;
    }
    return false;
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

/// One renderable item of the transcript in the current mode.
@immutable
class _ViewItem {
  const _ViewItem.node(this.nodeId) : group = null, expanded = false;

  const _ViewItem.group(this.group, {this.expanded = false}) : nodeId = null;

  final String? nodeId;
  final ActivityGroup? group;
  final bool expanded;

  String get firstId => nodeId ?? group!.firstId;
  String get lastId => nodeId ?? group!.lastId;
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
          message: 'Open this subagent’s conversation',
          child: Btn('Subagent #$id', icon: Glyphs.arrow_right, onTap: onOpen),
        ),
      ),
    );
  }
}

/// A user's mid-turn steering, signed and drawn apart from a turn prompt and
/// neutrally apart from a failure.
class _SteeringRow extends StatelessWidget {
  const _SteeringRow({required this.text});

  final String text;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Align(
      alignment: Alignment.centerRight,
      child: Padding(
        padding: const EdgeInsets.only(left: Space.s32, bottom: Space.s12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.end,
          children: [
            Text('You steered', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s2),
            Text(text, style: e.reading),
          ],
        ),
      ),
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

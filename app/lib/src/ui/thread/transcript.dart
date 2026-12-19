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

  @override
  State<Transcript> createState() => _TranscriptState();
}

class _TranscriptState extends State<Transcript> {
  final _controller = ScrollController();
  late final TranscriptSelection _selection =
      widget.selection ?? TranscriptSelection(textOf: widget.store.plainText);
  List<TranscriptRow> _rows = const [];
  List<ActivityGroup> _groups = const [];
  final _depthOf = <String, int>{};
  final _rowContexts = <String, BuildContext>{};
  Density _lastDensity = Density.comfortable;
  String? _lastCursor;

  void _recompute() {
    _rows = flattenRows(widget.store, widget.view);
    _depthOf
      ..clear()
      ..addEntries([for (final row in _rows) MapEntry(row.id, row.depth)]);
    _groups = projectActivity(widget.store, [for (final row in _rows) row.id]);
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
      final offset = widget.view.scrollOffset;
      if (offset != null) _restoreSoon(offset);
    }
  }

  @override
  void didUpdateWidget(Transcript old) {
    super.didUpdateWidget(old);
    if (old.store != widget.store) {
      old.store.removeListener(_onStore);
      widget.store.addListener(_onStore);
      _recompute();
    }
    if (old.view != widget.view) {
      old.view.removeListener(_onView);
      widget.view.addListener(_onView);
      _recompute();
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
    _recompute();
    final grew = _rows.length != before;
    setState(() {});
    if (grew && widget.view.following) _followSoon();
  }

  void _onView() {
    final density = widget.view.density;
    final cursor = widget.view.cursor;
    final modeChanged = density != _lastDensity;
    final cursorChanged = cursor != _lastCursor;
    _lastDensity = density;
    _lastCursor = cursor;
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
    if (modeChanged || cursorChanged) _revealSoon();
  }

  /// Keeps the selected node visible after a mode change or a cursor move,
  /// scrolled to its built row, or to the nearest position when its group is
  /// too far away to be built yet.
  void _revealSoon() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final cursor = widget.view.cursor;
      if (cursor == null) return;
      final group = _groupOf(cursor);
      final context =
          _rowContexts[cursor] ?? _rowContexts[group?.firstId ?? cursor];
      if (context != null && context.mounted) {
        unawaited(Scrollable.ensureVisible(context, alignment: 0.5));
        return;
      }
      final items = _items();
      final index = items.indexWhere(
        (item) =>
            item.nodeId == cursor ||
            (item.group?.ids.contains(cursor) ?? false),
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
        final context = _rowContexts[cursor];
        if (context != null && context.mounted) {
          unawaited(Scrollable.ensureVisible(context, alignment: 0.5));
        }
      });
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

  void _jumpToLive() {
    widget.view.following = true;
    if (_controller.hasClients) {
      _controller.jumpTo(_controller.position.maxScrollExtent);
    }
  }

  @override
  Widget build(BuildContext context) {
    final following = widget.view.following;
    final handoff = widget.view.handoff;
    return Column(
      children: [
        if (handoff != null)
          _HandoffHeader(
            handoff: handoff,
            now: widget.now ?? DateTime.now(),
            onOpenTask: widget.onOpenHandoff,
            onOpenAssignment: widget.onOpenAssignment,
            onRetry: widget.onRetryAssignment,
          ),
        if (!following && _rows.isNotEmpty)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: Space.s4),
            child: Btn(
              'Jump to live · $_liveHeadline',
              icon: Glyphs.arrow_down,
              onTap: _jumpToLive,
            ),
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
                        controller: _controller,
                        padding: const EdgeInsets.symmetric(
                          horizontal: Layout.pageSide,
                          vertical: Space.s12,
                        ),
                        itemCount: items.length,
                        itemBuilder: (context, index) {
                          final item = items[index];
                          final pinned = _asksFor(
                            item.lastId,
                            index == items.length - 1,
                          );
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
        SelectableRow(
          nodeId: id,
          child: _Row(
            nodeId: id,
            depth: _depthOf[id] ?? 0,
            store: widget.store,
            view: widget.view,
            density: mode,
            onOpen: widget.onOpenNode,
            onOpenSubagent: widget.onOpenSubagent,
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
      return wrap(SelectableRow(nodeId: group.firstId, child: summary));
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
              child: _Row(
                nodeId: id,
                depth: _depthOf[id] ?? 0,
                store: widget.store,
                view: widget.view,
                density: Density.comfortable,
                onOpen: widget.onOpenNode,
                onOpenSubagent: widget.onOpenSubagent,
              ),
            ),
          ),
      ],
    );
  }

  /// The asks alone, when the transcript has no row to pin them to: the same
  /// [_PinnedAsk] the rows carry, so a thread that has not happened yet still
  /// offers what is waiting on the person.
  Widget _asksAlone() {
    final asks = _allAsks;
    return ListView.builder(
      controller: _controller,
      padding: const EdgeInsets.symmetric(
        horizontal: Layout.pageSide,
        vertical: Space.s12,
      ),
      itemCount: asks.length,
      itemBuilder: (context, index) {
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
  });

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
          return TurnPrompt(text: message.content);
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
        return Narration(text: message.content);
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
          return Narration(
            text: [headline, if (rest.isNotEmpty) rest].join('\n\n'),
          );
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
        return Narration(text: text);
    }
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

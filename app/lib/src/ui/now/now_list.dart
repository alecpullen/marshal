import 'dart:async';

import '../../model/factory_hold.dart' show heldGroupTitle;
import '../../model/age.dart';
import '../../model/floor_seen_model.dart' show MovedMark;
import '../../model/inbox_model.dart' show AskState;
import '../../model/now_model.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../../model/work_item_outline.dart';
import '../kit/kit.dart';
import '../kit/press.dart';
import '../shared/work_item_outline_view.dart';
import '../shared/work_row_parts.dart';
import '../shell/keys.dart';

/// The Now list (Studio redesign D8, D9): the header's sentence, the groups
/// and their [WorkRow]s, with the selection named by the caller.
///
/// The header's needs-you and stopped counts are links that scroll to their
/// group with `Scrollable.ensureVisible` (taking `Motion.base`). Groups are
/// separated by space and a label, never a border or a box. *Done today*
/// starts collapsed to "Done today · N" and expands with a size transition.
/// `?show=needs` scrolls to *Needs you* on open and collapses the other
/// groups.
class NowList extends StatefulWidget {
  const NowList({
    super.key,
    required this.groups,
    required this.now,
    this.selectedHost,
    this.selectedId,
    this.showNeeds = false,
    this.empty = false,
    this.staleAge,
    this.onSelect,
    this.actionsFor,
    this.menuFor,
    this.onOpenFullPage,
    this.onCloseDetail,
    this.beside,
    this.projectFilter,
    this.onClearProject,
    this.moved,
    this.motionScope,
    this.outlines,
    this.statuses = const {},
  });

  /// What the list is narrowed to and which hosts answer: a change of it
  /// redraws the list at once, with nothing moving.
  final Object? motionScope;

  /// Reads the overviews a work-item row's outline adds; null draws none.
  final OutlineReader? outlines;

  /// The bridge's derived status for each host and item, which says what an
  /// item holds up.
  final Map<(String, String), FactoryItemStatus> statuses;

  /// The *Moved* mark of a row's item. Now draws the marks Work latched; it
  /// latches none of its own.
  final MovedMark? Function(NowEntry entry)? moved;

  /// The pane beside the list on a wide window, under the header that spans
  /// both (studio-work-layout N1). Null draws the list alone.
  final Widget? beside;

  /// The project the list is narrowed to, shown in the header with the way
  /// out of it (S3).
  final String? projectFilter;
  final VoidCallback? onClearProject;

  final List<NowGroup> groups;

  /// What a relative age is measured against.
  final DateTime now;

  /// The selected row's host and id, or null when nothing is selected.
  final String? selectedHost;
  final String? selectedId;

  /// `?show=needs` (D9): scrolls to *Needs you* on open and collapses the
  /// other groups.
  final bool showNeeds;

  /// The empty state is asked for (design-system.md §7): *Nothing needs you* is
  /// drawn, with running and ready work below it when there is any.
  final bool empty;

  /// The age of the last data, when the screen is stale; null otherwise.
  final String? staleAge;

  /// Opens a row's place: `/now/<host>/<id>`.
  final ValueChanged<NowEntry>? onSelect;

  /// A row's menu, behind `⋯` on a wide row.
  final List<MenuChoice> Function(BuildContext context, NowEntry entry)?
  menuFor;

  /// A row's inline actions (D6), at most two. The place draws them from the
  /// one set of ask rules a work item's page and an inbox card use, so a row
  /// never offers something the pane or the page would not do; null draws none.
  final List<AskAction> Function(BuildContext context, NowEntry entry)?
  actionsFor;

  /// Enter on a selected row (R7): opens its full page.
  final ValueChanged<NowEntry>? onOpenFullPage;

  /// Escape on the list (R7): closes the detail pane.
  final VoidCallback? onCloseDetail;

  @override
  State<NowList> createState() => _NowListState();
}

class _NowListState extends State<NowList> {
  /// One key per group, so a header link can scroll to it.
  final _keys = {for (final kind in NowGroupKind.values) kind: GlobalKey()};

  /// One key per row, so moving the selection scrolls it into view (R7).
  final _rowKeys = <(String, String), GlobalKey>{};

  /// The list's own focus node: the keys fire only while it holds the primary
  /// focus, so a text field keeps its letters (R7).
  final _focus = FocusNode(debugLabel: 'Now list');

  /// One line shown after `a` declines a destructive or multi-choice row.
  String? _notice;

  /// The groups whose rows are hidden.
  final _collapsed = <NowGroupKind>{};

  /// Whether the rows span more than one host, computed once per build.
  bool _manyHosts = false;

  /// What moves as rows come, go and change group.
  late final _changes = RowChanges(onSettled: () => setState(() {}));

  @override
  void dispose() {
    _focus.dispose();
    super.dispose();
  }

  /// The entries the list draws now, in drawing order (collapsed groups and
  /// their rows left out).
  List<NowEntry> _visible() => [
    for (final group in widget.groups)
      if (!_collapsed.contains(group.kind))
        for (final entry in group.entries) entry,
  ];

  NowEntry? _selectedEntry() {
    final host = widget.selectedHost;
    final id = widget.selectedId;
    if (host == null || id == null) return null;
    for (final entry in _visible()) {
      if (entry.host == host && entry.id == id) return entry;
    }
    return null;
  }

  void _move(int step) {
    if (!_focus.hasPrimaryFocus) return;
    final entries = _visible();
    if (entries.isEmpty) return;
    final selected = _selectedEntry();
    final index = selected == null
        ? -1
        : entries.indexWhere(
            (each) => each.host == selected.host && each.id == selected.id,
          );
    var next = index < 0
        ? (step > 0 ? 0 : -1)
        : (index + step).clamp(0, entries.length - 1);
    if (next < 0 || next == index) return;
    final target = entries[next];
    setState(() => _notice = null);
    widget.onSelect?.call(target);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final context = _rowKeys[(target.host, target.id)]?.currentContext;
      if (context == null) return;
      Scrollable.ensureVisible(
        context,
        duration: Motion.of(context, Motion.fast),
        curve: Motion.curve,
      );
    });
  }

  void _openRow() {
    if (!_focus.hasPrimaryFocus) return;
    final selected = _selectedEntry();
    if (selected == null) return;
    widget.onOpenFullPage?.call(selected);
  }

  void _closeDetail() {
    if (!_focus.hasPrimaryFocus) return;
    widget.onCloseDetail?.call();
  }

  void _primaryAction() {
    if (!_focus.hasPrimaryFocus) return;
    final selected = _selectedEntry();
    if (selected == null) return;
    final actions = widget.actionsFor?.call(context, selected) ?? const [];
    if (actions.isEmpty) return;
    final destructive =
        actions.length > 1 || actions.any((action) => action.destructive);
    if (destructive) {
      setState(() => _notice = 'Choose in the detail pane');
      return;
    }
    final action = actions.first;
    final tap = action.onTap;
    if (tap == null) {
      setState(() => _notice = 'Choose in the detail pane');
      return;
    }
    setState(() => _notice = null);
    tap();
  }

  @override
  void initState() {
    super.initState();
    _collapsed.add(NowGroupKind.doneToday);
    // The list takes the keyboard on open unless a text field already holds
    // it, so `j`/`k` and `a` work as soon as Now is shown (R7).
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _focus.hasFocus) return;
      final focused = FocusManager.instance.primaryFocus?.context;
      if (focused != null &&
          focused.findAncestorWidgetOfExactType<EditableText>() != null) {
        return;
      }
      _focus.requestFocus();
    });
    if (widget.showNeeds) {
      for (final group in widget.groups) {
        if (group.kind != NowGroupKind.needsYou) _collapsed.add(group.kind);
      }
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        _scrollTo(NowGroupKind.needsYou);
      });
    }
  }

  @override
  void didUpdateWidget(NowList oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.showNeeds && !oldWidget.showNeeds) {
      for (final group in widget.groups) {
        if (group.kind != NowGroupKind.needsYou) _collapsed.add(group.kind);
      }
      _collapsed.remove(NowGroupKind.needsYou);
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        _scrollTo(NowGroupKind.needsYou);
      });
    }
  }

  void _toggle(NowGroupKind kind) => setState(() {
    _collapsed.contains(kind) ? _collapsed.remove(kind) : _collapsed.add(kind);
  });

  void _scrollTo(NowGroupKind kind) {
    final target = _keys[kind]?.currentContext;
    if (target == null) return;
    Scrollable.ensureVisible(
      target,
      duration: Motion.of(target, Motion.base),
      curve: Motion.curve,
    );
  }

  /// How many entries [groups] holds of [kind].
  int _count(NowGroupKind kind) {
    var total = 0;
    for (final group in widget.groups) {
      if (group.kind == kind) total += group.entries.length;
    }
    return total;
  }

  /// Handles the list keys only while the list itself holds the primary focus,
  /// and ignores them otherwise — a focused row button keeps Enter, the arrows
  /// and Escape (R7).
  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (!_focus.hasPrimaryFocus) return KeyEventResult.ignored;
    final intent = listIntentFor(event);
    switch (intent) {
      case NextRowIntent():
        _move(1);
      case PreviousRowIntent():
        _move(-1);
      case OpenRowIntent():
        _openRow();
      case CloseDetailIntent():
        _closeDetail();
      case PrimaryActionIntent():
        _primaryAction();
      default:
        return KeyEventResult.ignored;
    }
    return KeyEventResult.handled;
  }

  @override
  Widget build(BuildContext context) {
    final groups = widget.groups;
    _manyHosts =
        {
          for (final group in groups)
            for (final entry in group.entries) entry.host,
        }.length >
        1;
    final showEmpty =
        widget.empty ||
        !groups.any(
          (group) =>
              group.kind == NowGroupKind.needsYou ||
              group.kind == NowGroupKind.stopped,
        );
    return Focus(
      focusNode: _focus,
      autofocus: true,
      onKeyEvent: _onKey,
      child: _list(context, groups, showEmpty),
    );
  }

  Widget _list(BuildContext context, List<NowGroup> groups, bool showEmpty) =>
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _header(context),
          Expanded(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Expanded(child: _scroll(context, groups, showEmpty)),
                ?widget.beside,
              ],
            ),
          ),
        ],
      );

  Widget _scroll(BuildContext context, List<NowGroup> groups, bool showEmpty) =>
      Align(
        alignment: Alignment.topCenter,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: Layout.pageList),
          child: SingleChildScrollView(
            key: const PageStorageKey<String>('now-list'),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                const SizedBox(height: Space.s12),
                if (_notice case final notice?)
                  Padding(
                    padding: const EdgeInsets.fromLTRB(
                      Space.s20,
                      0,
                      Space.s20,
                      Space.s16,
                    ),
                    child: Notice(text: notice),
                  ),
                if (widget.staleAge case final age?)
                  Padding(
                    padding: const EdgeInsets.fromLTRB(
                      Space.s20,
                      0,
                      Space.s20,
                      Space.s16,
                    ),
                    child: StateMessage.stale(
                      age: age,
                      detail:
                          'The fleet has not answered; this is what it last '
                          'said.',
                    ),
                  ),
                if (showEmpty)
                  Padding(
                    padding: const EdgeInsets.fromLTRB(
                      Space.s20,
                      0,
                      Space.s20,
                      Space.s16,
                    ),
                    child: StateMessage.empty(message: 'Nothing needs you'),
                  ),
                ..._changes.draw(
                  context,
                  [
                    for (final (index, group) in groups.indexed)
                      MotionGroup(
                        group.kind,
                        move: groupMoveOf(group),
                        open: !_collapsed.contains(group.kind),
                        heading: KeyedSubtree(
                          key: _keys[group.kind],
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              if (index > 0) const SizedBox(height: Space.s20),
                              _heading(context, group),
                            ],
                          ),
                        ),
                        items: [
                          for (final entry in group.entries)
                            _row(context, entry),
                        ],
                      ),
                  ],
                  scope: widget.motionScope,
                  still: widget.staleAge != null,
                ),
                const SizedBox(height: Space.s32),
              ],
            ),
          ),
        ),
      );

  /// What Now puts in the bar (D8): the summary sentence as its fact, and the
  /// project filter in force as its one action.
  Widget _header(BuildContext context) {
    final project = widget.projectFilter;
    final facts = _summary(context);
    final actions = <Widget>[
      if (project != null)
        BarFilter(
          label: 'Project: $project',
          clearLabel: 'Show every project',
          onClear: widget.onClearProject,
        ),
    ];
    return TopBarScope.maybeOf(context)
            ?.bar(title: 'Now', facts: facts, actions: actions) ??
        TopBar(title: 'Now', facts: facts, actions: actions);
  }

  /// `nowSummary`'s parts in `small`: the needs-you and stopped counts are
  /// `bodyStrong` and links that scroll to their group.
  List<Widget> _summary(BuildContext context) {
    final e = Ember.of(context);
    final summary = nowSummary(widget.groups);
    if (summary.isEmpty) return const [];
    final parts = summary.split(' · ');
    final needs = _count(NowGroupKind.needsYou);
    final stopped = _count(NowGroupKind.stopped);
    final needsIndex = needs > 0 ? 0 : -1;
    final stoppedIndex = stopped > 0 ? (needs > 0 ? 1 : 0) : -1;
    final children = <Widget>[];
    for (var i = 0; i < parts.length; i++) {
      final part = parts[i];
      final kind = i == needsIndex
          ? NowGroupKind.needsYou
          : i == stoppedIndex
          ? NowGroupKind.stopped
          : null;
      final words = kind == null
          ? Text(part, style: e.small.tint(e.muted))
          : Press(
              onTap: () => _scrollTo(kind),
              builder: (context, state) => Text(
                part,
                style: e.bodyStrong.tint(
                  state.hovered ? e.accent : nowGroupColour(e, kind),
                ),
              ),
            );
      // Each part is a fact of its own, with the point before it, so the bar
      // drops the last ones first.
      children.add(
        i == 0
            ? words
            : Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text('·', style: e.small.tint(e.muted)),
                  const SizedBox(width: Space.s8),
                  words,
                ],
              ),
      );
    }
    return children;
  }

  /// A group's heading: its label in its status colour, and its count.
  /// Collapsed, it reads "Done today · N".
  Widget _heading(BuildContext context, NowGroup group) {
    final e = Ember.of(context);
    final collapsed = _collapsed.contains(group.kind);
    final title = nowGroupTitle(group.kind);
    final colour = nowGroupColour(e, group.kind);
    // Only *Done today* collapses its label to "Done today · N"; the other
    // groups keep their title and count, and only their rows are hidden.
    final folded = collapsed && group.kind == NowGroupKind.doneToday;
    final label = folded ? '$title · ${group.entries.length}' : title;
    return Press(
      onTap: () => _toggle(group.kind),
      builder: (context, state) => Padding(
        padding: const EdgeInsets.fromLTRB(
          Space.s12,
          Space.s8,
          Space.s12,
          Space.s4,
        ),
        child: Row(
          children: [
            Flexible(
              child: CutText(label, maxLines: 1, style: e.label.tint(colour)),
            ),
            if (!folded) ...[
              const SizedBox(width: Space.s8),
              Text('${group.entries.length}', style: e.monoSmall.tint(e.muted)),
            ],
          ],
        ),
      ),
    );
  }

  MotionRow _row(BuildContext context, NowEntry entry) {
    final status = nowStatusOf(entry.kind);
    final since = entry.since;
    final stage = entry.stage;
    final round = entry.round;
    final tooltip = round != null && round.isNotEmpty
        ? round
        : entry.order != null
        ? stageWordOf(entry.order!.stage)
        : 'Stage';
    final selected =
        widget.selectedHost == entry.host && widget.selectedId == entry.id;
    final rowKey = _rowKeys.putIfAbsent((entry.host, entry.id), GlobalKey.new);
    final parts = nowRowParts(entry, nowSentenceOf(entry), widget.moved);
    final order = entry.order;
    final age = since == null ? '' : relativeAge(since, widget.now);
    return MotionRow(
      (entry.host, entry.id),
      move: rowMoveOf(entry.merge),
      wrap: (row) => KeyedSubtree(key: rowKey, child: row),
      LayoutBuilder(
        builder: (context, constraints) {
          final row = WorkRow(
            status: status,
            title: entry.title,
            sentence: parts.sentence,
            tail: parts.tail,
            warning: parts.warning,
            stage: stage == null
                ? null
                : StageMarker(
                    stages: entry.stages,
                    current: stage,
                    status: status,
                    tooltip: tooltip,
                  ),
            where: entry.where,
            age: age,
            ageTip: since == null ? null : exactTimeLabel(since),
            actions: widget.actionsFor?.call(context, entry) ?? const [],
            menu:
                WorkRow.fitsMenu(
                  context,
                  constraints.maxWidth,
                  constraints.maxWidth < Layout.narrow
                      ? WorkRowForm.narrow
                      : WorkRowForm.wide,
                )
                ? widget.menuFor?.call(context, entry)
                : null,
            selected: selected,
            // The row whose page is open beside (or over) the list says more
            // than its outline would (spec O6).
            peeked: order != null && !selected,
            onTap: () {
              _focus.requestFocus();
              widget.onSelect?.call(entry);
            },
            form: constraints.maxWidth < Layout.narrow
                ? WorkRowForm.narrow
                : WorkRowForm.wide,
          );
          if (order == null || selected) return row;
          final outlineNow = nowOutlineNow(
            status: status,
            sentence: parts.sentence,
            age: age,
          );
          return Peek(
            side: PeekSide.below,
            listenable: widget.outlines,
            onRest: widget.outlines == null
                ? null
                : () => unawaited(
                    widget.outlines!.want(order.host, order.item.id),
                  ),
            builder: (context) {
              final outline = workItemOutlineOf(
                order,
                now: outlineNow,
                overview: widget.outlines?.of(order.host, order.item.id),
                holdsUp:
                    widget
                        .statuses[(order.host, order.item.id)]
                        ?.blockedQueuedCount ??
                    0,
                host: _manyHosts ? order.host : '',
              );
              return WorkItemOutlineView(outline, status: status);
            },
            child: row,
          );
        },
      ),
    );
  }
}

/// The outline's line about now on Now: the row's status words, its sentence
/// and its age, each once, leaving the status words out when the sentence
/// starts with them.
String nowOutlineNow({
  required Status status,
  required String sentence,
  required String age,
}) {
  final tip = status.word;
  final said = sentence.trim();
  return [
    if (tip.isNotEmpty && !said.toLowerCase().startsWith(tip.toLowerCase()))
      tip,
    if (said.isNotEmpty) said,
    if (age.isNotEmpty) age,
  ].join(' \u00B7 ');
}

/// The bridge's words for the row, unless the last answer to its ask failed:
/// then the refusal is what the row says, so it is seen where the answer was
/// given and not only after opening the pane.
String nowSentenceOf(NowEntry entry) {
  final ask = entry.ask;
  if (ask != null && ask.state == AskState.failed) {
    final error = (ask.error ?? '').trim();
    return error.isEmpty ? 'The answer did not go through.' : error;
  }
  return entry.sentence;
}

String nowGroupTitle(NowGroupKind kind) => switch (kind) {
  NowGroupKind.needsYou => 'Needs you',
  NowGroupKind.stopped => 'Stopped',
  NowGroupKind.running => 'Running',
  NowGroupKind.ready => 'Ready to merge',
  NowGroupKind.held => heldGroupTitle,
  NowGroupKind.doneToday => 'Done today',
};

Color nowGroupColour(Ember e, NowGroupKind kind) => switch (kind) {
  NowGroupKind.needsYou => e.warn,
  NowGroupKind.stopped => e.err,
  NowGroupKind.running => e.active,
  NowGroupKind.ready => e.ok,
  NowGroupKind.held || NowGroupKind.doneToday => e.muted,
};

Status nowStatusOf(NowGroupKind kind) => switch (kind) {
  NowGroupKind.needsYou => Status.needsYou,
  NowGroupKind.stopped => Status.failed,
  NowGroupKind.running => Status.running,
  NowGroupKind.ready => Status.ready,
  NowGroupKind.held || NowGroupKind.doneToday => Status.idle,
};

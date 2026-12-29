import 'dart:async';

import 'package:flutter/services.dart';

import '../../model/floor_list_model.dart';
import '../../model/merge_phase.dart';
import '../../model/now_model.dart' show stageWordOf;
import '../../model/factory_priority.dart';
import '../../model/floor_model.dart' show FloorUnreadableRow, hostLossWords;
import '../../model/floor_seen_model.dart' show MovedMark;
import '../../model/stack_merge.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../../model/work_item_outline.dart';
import '../factory/stack_merge_sheet.dart';
import '../kit/kit.dart';
import '../kit/press.dart';
import '../shared/phone_row.dart';
import '../shared/work_item_outline_view.dart';
import '../shared/work_row_parts.dart';
import '../shell/keys.dart';
import 'floor_wait.dart';

/// The Waiting on grouping, in the order the person reads it: what needs
/// them, then what is running, then what is ready to merge, then what is
/// queued. The model lists ready first; the order is decided where it is
/// drawn. Another grouping's groups keep the order they came in.
List<FloorListGroup> _drawnFloorOrder(List<FloorListGroup> groups) {
  const order = [
    floorYouGroupKey,
    floorWorkingGroupKey,
    floorChecksGroupKey,
    floorReadyGroupKey,
    floorQueuedGroupKey,
    floorPausedGroupKey,
    floorMergedGroupKey,
  ];
  if (groups.any((group) => !order.contains(group.key))) return groups;
  return [...groups]
    ..sort((a, b) => order.indexOf(a.key).compareTo(order.indexOf(b.key)));
}

class FloorList extends StatefulWidget {
  const FloorList({
    super.key,
    required this.groups,
    required this.folded,
    required this.onOpen,
    required this.onAct,
    required this.onToggleGroup,
    this.sets = const <FloorSet>[],
    this.onSet,
    this.onMoveQueueRow,
    this.queueNotice,
    this.headAction,
    this.showHosts = false,
    this.rowKey,
    this.moved,
    this.selected,
    this.actionsFor,
    this.phone = false,
    this.column = false,
    this.outlines,
    this.allActionsFor,
    this.menuFor,
    this.onOpenFullPage,
    this.onCloseDetail,
    this.selecting = false,
    this.picked = const {},
    this.onPick,
    this.pickFailure,
    this.selectionBar,
    this.motionScope,
    this.still = false,
    this.stackMergeFor,
    this.stackProgressFor,
  });

  /// Builds the stack sheet's model for a host and item, so the box's
  /// *Merge stack* opens the same sheet as the item's page. Null draws no
  /// button.
  final StackMergeModel? Function(String host, String itemID)? stackMergeFor;

  /// Where a running stack stands for [row]'s item, when the screen has the
  /// host's statuses. Null derives it from the items the list holds.
  final StackProgress? Function(FloorListRow row)? stackProgressFor;

  /// What the list is narrowed to, how it is grouped and which hosts it
  /// reads: a change of it redraws the list at once, with nothing moving.
  final Object? motionScope;

  /// The data is stale, so nothing moves.
  final bool still;

  /// The list column beside an open page (studio-work-layout W2): narrow rows
  /// with no buttons, and no header of its own.
  final bool column;

  /// A phone's list (Studio redesign D16): rows from edge to edge with swipe
  /// and long press, and no header: the page's large title says Work.
  final bool phone;

  /// Reads the overviews the outline adds; null draws no outline.
  final OutlineReader? outlines;

  /// Every action a phone row admits, for its long press.
  final List<AskAction> Function(BuildContext context, FloorListRow row)?
  allActionsFor;

  /// The groups, in the order the list draws them.
  final List<FloorListGroup> groups;

  /// The sets the rows can be filtered to: each row whose item belongs to one
  /// draws its tag.
  final List<FloorSet> sets;

  /// Chooses the set a row's tag names.
  final ValueChanged<FloorSet>? onSet;

  /// Ranks a numbered row beside another, by its id.
  final void Function(String itemID, {String? before, String? after})?
  onMoveQueueRow;

  /// A line drawn under the Queued heading: why a move was refused, or that
  /// the run order could not be read.
  final Widget? queueNotice;

  /// The filter action in the list's head, when the list draws its own.
  final Widget? headAction;

  /// The keys of the groups that are folded: their rows are counted in the
  /// heading and not drawn.
  final Set<String> folded;

  /// Whether a row names the host its item lives on. Two daemons can hold work
  /// whose project roots read the same, so a floor showing more than one host
  /// says which one each row is about (remote-studio F06).
  final bool showHosts;

  final Key Function(FloorListRow row)? rowKey;

  /// Opens the item a row is about.
  final void Function(FloorListRow row) onOpen;

  /// The row's primary action when [actionsFor] is not given: it opens the item
  /// at its ask (D3). It never answers one itself.
  final void Function(FloorListRow row) onAct;

  /// The selected row's host and id, drawn with the `selected` fill.
  final ({String host, String id})? selected;

  /// A row's inline actions, at most two, built from the one set of ask rules
  /// the item's page, the Inbox and Now use (`ItemAskController`), so a row
  /// never offers what the pane would not do. Null draws the row's own
  /// [FloorListRow.action] as one button that opens the item.
  final List<AskAction> Function(BuildContext context, FloorListRow row)?
  actionsFor;

  /// A row's menu, behind `⋯` on a wide row.
  final List<MenuChoice> Function(BuildContext context, FloorListRow row)?
  menuFor;

  final ValueChanged<String> onToggleGroup;

  /// The `Moved` mark a row draws, when its item changed while the person
  /// was not looking (spec B.2).
  final MovedMark? Function(FloorListRow row)? moved;

  /// Enter on the selected row (R7): opens its full page.
  final void Function(FloorListRow row)? onOpenFullPage;

  /// Escape on the list (R7): closes the detail pane.
  final VoidCallback? onCloseDetail;

  /// Whether the person is choosing several rows to hold or release (W4): a
  /// check sits before each row and a tap picks or unpicks it.
  final bool selecting;

  /// The host and item id of every picked row.
  final Set<(String, String)> picked;

  /// Picks or unpicks [row], while [selecting].
  final void Function(FloorListRow row)? onPick;

  /// Why [row]'s last bulk hold or release failed, shown in the row.
  final String? Function(FloorListRow row)? pickFailure;

  /// The bar over the list, with the count, the actions and *Done*.
  final Widget? selectionBar;

  @override
  State<FloorList> createState() => _FloorListState();
}

class _FloorListState extends State<FloorList> {
  /// The list's own focus node: the keys fire only while it holds the primary
  /// focus, so a text field keeps its letters (R7).
  final _focus = FocusNode(debugLabel: 'Work list');

  /// One key per row, so moving the selection scrolls it into view (R7).
  final _rowKeys = <(String, String), GlobalKey>{};

  /// One line shown after `a` declines a destructive or multi-choice row.
  String? _notice;

  /// What moves as rows come, go and change group.
  late final _changes = RowChanges(onSettled: () => setState(() {}));

  @override
  void initState() {
    super.initState();
    // The list takes the keyboard on open unless a text field already holds
    // it, so `j`/`k` and `a` work as soon as Work is shown (R7).
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _focus.hasFocus) return;
      final focused = FocusManager.instance.primaryFocus?.context;
      if (focused != null &&
          focused.findAncestorWidgetOfExactType<EditableText>() != null) {
        return;
      }
      _focus.requestFocus();
    });
  }

  @override
  void dispose() {
    _focus.dispose();
    super.dispose();
  }

  /// The rows the list draws now, in drawing order (folded groups left out).
  List<FloorListRow> _visible() => [
    for (final group in _drawnFloorOrder(widget.groups))
      if (!widget.folded.contains(group.key)) ...group.rows,
  ];

  FloorListRow? _selectedRow() {
    final selected = widget.selected;
    if (selected == null) return null;
    for (final row in _visible()) {
      if (row.order.host == selected.host && row.order.item.id == selected.id) {
        return row;
      }
    }
    return null;
  }

  void _move(int step) {
    if (!_focus.hasPrimaryFocus) return;
    final rows = _visible();
    if (rows.isEmpty) return;
    final selected = _selectedRow();
    final index = selected == null ? -1 : rows.indexOf(selected);
    final next = index < 0
        ? (step > 0 ? 0 : -1)
        : (index + step).clamp(0, rows.length - 1);
    if (next < 0 || next == index) return;
    final target = rows[next];
    setState(() => _notice = null);
    widget.onOpen(target);
    _reveal((target.order.host, target.order.item.id));
  }

  /// Scrolls the row of [id] into view, and only when it is off screen (W4).
  void _reveal((String, String) id) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final context = _rowKeys[id]?.currentContext;
      if (context == null) return;
      for (final policy in const [
        ScrollPositionAlignmentPolicy.keepVisibleAtStart,
        ScrollPositionAlignmentPolicy.keepVisibleAtEnd,
      ]) {
        unawaited(Scrollable.ensureVisible(context, alignmentPolicy: policy));
      }
    });
  }

  @override
  void didUpdateWidget(FloorList oldWidget) {
    super.didUpdateWidget(oldWidget);
    final selected = widget.selected;
    if (widget.column && selected != null && selected != oldWidget.selected) {
      _reveal((selected.host, selected.id));
    }
  }

  void _openRow() {
    if (!_focus.hasPrimaryFocus) return;
    final row = _selectedRow();
    if (row == null) return;
    widget.onOpenFullPage?.call(row);
  }

  void _closeDetail() {
    if (!_focus.hasPrimaryFocus) return;
    widget.onCloseDetail?.call();
  }

  void _primaryAction() {
    if (!_focus.hasPrimaryFocus) return;
    final row = _selectedRow();
    if (row == null) return;
    final actions =
        widget.actionsFor?.call(context, row) ??
        [
          if (row.action != null)
            AskAction(
              row.action!,
              primary: true,
              onTap: () => widget.onAct(row),
            ),
        ];
    if (actions.isEmpty) return;
    final destructive =
        actions.length > 1 || actions.any((action) => action.destructive);
    if (destructive) {
      setState(
        () => _notice = widget.column
            ? 'Choose on the item\u2019s page'
            : 'Choose in the detail pane',
      );
      return;
    }
    final tap = actions.first.onTap;
    if (tap == null) {
      setState(
        () => _notice = widget.column
            ? 'Choose on the item\u2019s page'
            : 'Choose in the detail pane',
      );
      return;
    }
    setState(() => _notice = null);
    tap();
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
    return Focus(
      focusNode: _focus,
      autofocus: true,
      onKeyEvent: _onKey,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (_notice case final notice?)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s12,
                0,
                Space.s12,
                Space.s8,
              ),
              child: Notice(text: notice),
            ),
          ?widget.selectionBar,
          _FloorListView(
            changes: _changes,
            motionScope: widget.motionScope ?? '',
            still: widget.still,
            groups: widget.groups,
            folded: widget.folded,
            onOpen: (row) {
              _focus.requestFocus();
              widget.onOpen(row);
            },
            onAct: widget.onAct,
            onToggleGroup: widget.onToggleGroup,
            sets: widget.sets,
            onSet: widget.onSet,
            onMoveQueueRow: widget.onMoveQueueRow,
            queueNotice: widget.queueNotice,
            headAction: widget.headAction,
            showHosts: widget.showHosts,
            rowKey: widget.rowKey,
            scrollKey: (row) => _rowKeys.putIfAbsent((
              row.order.host,
              row.order.item.id,
            ), GlobalKey.new),
            moved: widget.moved,
            selected: widget.selected,
            actionsFor: widget.actionsFor,
            phone: widget.phone,
            column: widget.column,
            outlines: widget.outlines,
            allActionsFor: widget.allActionsFor,
            menuFor: widget.menuFor,
            selecting: widget.selecting,
            picked: widget.picked,
            onPick: widget.onPick,
            pickFailure: widget.pickFailure,
            stackMergeFor: widget.stackMergeFor,
            stackProgressFor: widget.stackProgressFor,
          ),
        ],
      ),
    );
  }
}

class _FloorListView extends StatelessWidget {
  const _FloorListView({
    required this.changes,
    required this.motionScope,
    required this.still,
    required this.groups,
    required this.folded,
    required this.onOpen,
    required this.onAct,
    required this.onToggleGroup,
    this.sets = const <FloorSet>[],
    this.onSet,
    this.onMoveQueueRow,
    this.queueNotice,
    this.headAction,
    this.showHosts = false,
    this.rowKey,
    this.scrollKey,
    this.moved,
    this.selected,
    this.actionsFor,
    this.menuFor,
    this.phone = false,
    this.column = false,
    this.outlines,
    this.allActionsFor,
    this.selecting = false,
    this.picked = const {},
    this.onPick,
    this.pickFailure,
    this.stackMergeFor,
    this.stackProgressFor,
  });

  final StackMergeModel? Function(String host, String itemID)? stackMergeFor;
  final StackProgress? Function(FloorListRow row)? stackProgressFor;

  final RowChanges changes;
  final Object motionScope;
  final bool still;
  final bool phone;
  final bool column;
  final OutlineReader? outlines;
  final bool selecting;
  final Set<(String, String)> picked;
  final void Function(FloorListRow row)? onPick;
  final String? Function(FloorListRow row)? pickFailure;

  final List<AskAction> Function(BuildContext context, FloorListRow row)?
  allActionsFor;

  /// Whether a phone's rows name their project: only when there is more than
  /// one to tell apart (D16).
  bool get showProjects =>
      {
        for (final group in groups)
          for (final row in group.rows) row.order.projectName,
      }.length >
      1;

  /// The groups, in the order the list draws them.
  final List<FloorListGroup> groups;

  /// The sets the rows can be filtered to: each row whose item belongs to one
  /// draws its tag.
  final List<FloorSet> sets;

  /// Chooses the set a row's tag names.
  final ValueChanged<FloorSet>? onSet;

  /// Ranks a numbered row beside another, by its id.
  final void Function(String itemID, {String? before, String? after})?
  onMoveQueueRow;

  /// A line drawn under the Queued heading: why a move was refused, or that
  /// the run order could not be read.
  final Widget? queueNotice;

  /// The filter action in the list's head, when the list draws its own.
  final Widget? headAction;

  /// The keys of the groups that are folded: their rows are counted in the
  /// heading and not drawn.
  final Set<String> folded;

  /// Whether a row names the host its item lives on. Two daemons can hold work
  /// whose project roots read the same, so a floor showing more than one host
  /// says which one each row is about (remote-studio F06).
  final bool showHosts;

  final Key Function(FloorListRow row)? rowKey;

  /// One key per row for the list's own scroll-into-view after a key press
  /// (R7). Separate from [rowKey] so the screen's own anchor keys stay on the
  /// rows they were built for.
  final Key Function(FloorListRow row)? scrollKey;

  /// Opens the item a row is about.
  final void Function(FloorListRow row) onOpen;

  /// The row's primary action when [actionsFor] is not given: it opens the item
  /// at its ask (D3). It never answers one itself.
  final void Function(FloorListRow row) onAct;

  /// The selected row's host and id, drawn with the `selected` fill.
  final ({String host, String id})? selected;

  /// A row's inline actions, at most two, built from the one set of ask rules
  /// the item's page, the Inbox and Now use (`ItemAskController`), so a row
  /// never offers what the pane would not do. Null draws the row's own
  /// [FloorListRow.action] as one button that opens the item.
  final List<AskAction> Function(BuildContext context, FloorListRow row)?
  actionsFor;

  /// A row's menu, behind `⋯` on a wide row.
  final List<MenuChoice> Function(BuildContext context, FloorListRow row)?
  menuFor;

  final ValueChanged<String> onToggleGroup;

  /// The `Moved` mark a row draws, when its item changed while the person
  /// was not looking (spec B.2).
  final MovedMark? Function(FloorListRow row)? moved;

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final narrow = phone || column || constraints.maxWidth < Layout.narrow;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            if (!phone && !column) _header(context),
            ...changes.draw(
              context,
              [
                for (final group in _drawnFloorOrder(groups))
                  _group(context, group, narrow: narrow),
              ],
              scope: motionScope,
              still: still,
            ),
          ],
        );
      },
    );
  }

  /// The head of the list: how many items are open, and the filter action when
  /// the screen gave one.
  Widget _header(BuildContext context) {
    final open = groups.fold(
      0,
      (total, group) =>
          total +
          group.rows.where((row) => row.group != FloorWaitGroup.merged).length,
    );
    return ListHeader(title: '$open open', actions: [?headAction]);
  }

  /// A group: its label, then its rows unless it is folded. Groups are
  /// separated by space and a coloured word, never a border or a box.
  MotionGroup _group(
    BuildContext context,
    FloorListGroup group, {
    required bool narrow,
  }) {
    final isFolded = folded.contains(group.key);
    // A group whose last rows are leaving goes with them.
    final leaving =
        group.unreadable.isEmpty &&
        group.rows.isNotEmpty &&
        group.rows.every((row) => row.merge == MergePhase.leaving);
    return MotionGroup(
      group.key,
      move: leaving ? RowMove.leaving : RowMove.rest,
      open: !isFolded,
      footer: phone ? null : const SizedBox(height: Space.s12),
      heading: Column(
        key: ValueKey(group.key),
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          _heading(context, group, folded: isFolded),
          if (group.key == floorQueuedGroupKey &&
              !isFolded &&
              queueNotice != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s12,
                0,
                Space.s12,
                Space.s8,
              ),
              child: queueNotice!,
            ),
          if (phone && !isFolded) const Hairline(),
        ],
      ),
      items: [
        ..._groupItems(context, group, narrow: narrow),
        for (final (index, row) in group.unreadable.indexed)
          MotionRow(('unreadable', index), _unreadableRow(context, row)),
      ],
    );
  }

  /// The group's rows as motion items: each stack of [group.stacks] as one
  /// box around its rows, at the place of its first, and every other row on
  /// its own. A stack missing a row (a filtered list) keeps only the rows the
  /// filter holds and draws no button.
  List<MotionItem> _groupItems(
    BuildContext context,
    FloorListGroup group, {
    required bool narrow,
  }) {
    final present = {for (final row in group.rows) row};
    final stacks = [
      for (final stack in group.stacks)
        if (stack.length >= 2) stack,
    ];
    final visibleOf = <int, List<FloorListRow>>{};
    final missingOf = <int, bool>{};
    final stackOf = <FloorListRow, int>{};
    for (final (index, stack) in stacks.indexed) {
      final visible = stack.where(present.contains).toList();
      visibleOf[index] = visible;
      missingOf[index] = visible.length < stack.length;
      for (final row in visible) {
        stackOf[row] = index;
      }
    }
    final emitted = <int>{};
    final items = <MotionItem>[];
    for (final row in group.rows) {
      final index = stackOf[row];
      if (index == null) {
        items.add(_rowMotion(context, row, narrow: narrow));
        continue;
      }
      if (!emitted.add(index)) continue;
      final visible = visibleOf[index]!;
      if (visible.length == 1) {
        items.add(_rowMotion(context, visible.single, narrow: narrow));
      } else {
        items.add(
          _stackMotion(
            context,
            visible,
            narrow: narrow,
            missing: missingOf[index]!,
          ),
        );
      }
    }
    return items;
  }

  MotionRow _rowMotion(
    BuildContext context,
    FloorListRow row, {
    required bool narrow,
    String? sentenceOverride,
  }) => MotionRow(
    (row.order.host, row.order.item.id),
    move: rowMoveOf(row.merge),
    _row(context, row, narrow: narrow, sentenceOverride: sentenceOverride),
    // The screen's and the list's keys are the live row's alone.
    wrap: (child) => KeyedSubtree(
      key: rowKey?.call(row) ?? ValueKey((row.order.host, row.order.item.id)),
      child: KeyedSubtree(key: scrollKey?.call(row), child: child),
    ),
  );

  /// One box around a stack's rows: the rows in merge order with their own
  /// line, and the foot that says they are built on each other with the one
  /// *Merge stack* button (or, while it runs, the progress line).
  MotionRow _stackMotion(
    BuildContext context,
    List<FloorListRow> stack, {
    required bool narrow,
    required bool missing,
  }) {
    final e = Ember.of(context);
    final running = stack.any((row) => _runningStackId(row.order.item) != null);
    final progress = running
        ? (stackProgressFor?.call(stack.first) ?? _derivedStackProgress(stack))
        : null;
    final rows = <Widget>[];
    for (final (index, row) in stack.indexed) {
      final number = _prNumber(row);
      final progressLine = running && progress != null
          ? progress.rows
                .where((each) => each.itemID == row.order.item.id)
                .firstOrNull
                ?.line
          : null;
      final String? stackSentence;
      if (progressLine != null) {
        stackSentence = '$progressLine \u00B7 #$number';
      } else if (missing) {
        // The filter hid a row of the stack, so the order the list shows is
        // not the stack's: keep the row's own line instead of naming a place
        // the person cannot see.
        stackSentence = null;
      } else if (index == 0) {
        stackSentence = 'Merges first \u00B7 #$number';
      } else {
        stackSentence = 'Built on the one above \u00B7 #$number';
      }
      // The row's own decoration is drawn by `_row` already; only its identity
      // stays a plain widget key here, because the GlobalKeys live on the
      // box's live wrapper (`wrap`), never inside a box that may be leaving.
      rows.add(
        KeyedSubtree(
          key: ValueKey((row.order.host, row.order.item.id)),
          child: _row(
            context,
            row,
            narrow: narrow,
            sentenceOverride: stackSentence,
            hideActions: true,
          ),
        ),
      );
      if (index < stack.length - 1) {
        rows.add(const Hairline());
      }
    }
    final top = stack.last;
    Widget? button;
    if (!running && !missing && stackMergeFor != null) {
      button = Btn(
        'Merge stack (${stack.length})',
        onTap: () =>
            _openStackMerge(context, top.order.host, top.order.item.id),
      );
    }
    final foot = running && progress != null
        ? Text(progress.line, style: e.small.tint(e.muted))
        : Row(
            children: [
              Expanded(
                child: Text(
                  'Built on each other',
                  style: e.small.tint(e.muted),
                ),
              ),
              if (button != null) ...[const SizedBox(width: Space.s8), button],
            ],
          );
    return MotionRow(
      ('stack', stack.first.order.host, stack.first.order.item.id),
      move: rowMoveOf(stack.first.merge),
      Box(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            ...rows,
            const SizedBox(height: Space.s8),
            const Hairline(),
            const SizedBox(height: Space.s8),
            foot,
          ],
        ),
      ),
      // The box's live copy alone carries the first row's GlobalKeys, so a
      // box that dissolves never keeps them beside the plain rows it becomes.
      wrap: (child) => KeyedSubtree(
        key:
            rowKey?.call(stack.first) ??
            ValueKey((stack.first.order.host, stack.first.order.item.id)),
        child: KeyedSubtree(key: scrollKey?.call(stack.first), child: child),
      ),
    );
  }

  String? _runningStackId(FactoryItem item) {
    final stack = item.completion?.stack;
    if (stack == null) return null;
    if (stack.state == FactoryStackMergeState.factoryStackMergeWaiting ||
        stack.state == FactoryStackMergeState.factoryStackMergeMerging) {
      return stack.id;
    }
    return null;
  }

  StackProgress? _derivedStackProgress(List<FloorListRow> stack) {
    final allItems = [
      for (final each in groups)
        for (final row in each.rows) row.order.item,
    ];
    for (final row in stack) {
      final progress = stackProgressOf(row.order.item, items: allItems);
      if (progress != null) return progress;
    }
    return null;
  }

  int _prNumber(FloorListRow row) {
    final prs = row.order.item.pRs;
    if (prs.isEmpty) return 0;
    return prs.last.number;
  }

  Future<void> _openStackMerge(
    BuildContext context,
    String host,
    String itemID,
  ) async {
    final model = stackMergeFor?.call(host, itemID);
    if (model == null) return;
    try {
      await showStackMergeSheet(context, model);
    } finally {
      model.dispose();
    }
  }

  /// A group's heading: its label in the group's status colour, and how many
  /// rows it holds (D3). It folds the group; a folded one draws a chevron.
  Widget _heading(
    BuildContext context,
    FloorListGroup group, {
    required bool folded,
  }) {
    final e = Ember.of(context);
    final colour = _groupColour(context, group);
    return Press(
      onTap: () => onToggleGroup(group.key),
      builder: (context, state) => ConstrainedBox(
        constraints: BoxConstraints(
          minHeight: column ? Sizes.control : Sizes.touch,
        ),
        child: Padding(
          padding: EdgeInsets.fromLTRB(
            phone ? Space.s16 : (column ? Space.s8 : Space.s12),
            Space.s8,
            phone ? Space.s16 : (column ? Space.s8 : Space.s12),
            Space.s4,
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              if (folded) ...[
                Icon(Glyphs.chevron_right, size: Sizes.iconRow, color: e.muted),
                const SizedBox(width: Space.s4),
              ],
              Flexible(
                child: CutText(
                  group.title,
                  maxLines: 1,
                  style: e.label.tint(colour),
                ),
              ),
              const SizedBox(width: Space.s8),
              Text('${group.count}', style: e.monoSmall.tint(e.muted)),
            ],
          ),
        ),
      ),
    );
  }

  /// A group's label colour: coloured by the party that has the next move, as
  /// Now's are.
  Color _groupColour(BuildContext context, FloorListGroup group) {
    final e = Ember.of(context);
    final own = group.ownRows;
    if (own.isEmpty) return e.muted;
    final first = own.first;
    return switch (first.group) {
      FloorWaitGroup.you => first.stopped ? e.err : e.warn,
      FloorWaitGroup.working => e.active,
      FloorWaitGroup.ready => e.ok,
      FloorWaitGroup.checks ||
      FloorWaitGroup.queued ||
      FloorWaitGroup.held ||
      FloorWaitGroup.paused ||
      FloorWaitGroup.merged => e.muted,
    };
  }

  /// What the row's dot says: the merge's own words while one holds it.
  static String _statusTip(FloorListRow row) => row.merge?.holds == true
      ? row.merge!.words
      : waitWord(row.group, stopped: row.stopped);

  /// The row's status as the kit draws it: who has the move, and — as Now does
  /// — *failed* when the bridge gave the item a cause for stopping.
  static Status _statusOf(FloorListRow row) =>
      row.group == FloorWaitGroup.you && row.stopped
      ? Status.failed
      : waitStatus(row.group);

  /// One [WorkRow] (D6): the dot, the title, the bridge's sentence, the stage
  /// marker, the age and — for an item waiting on a person — its actions.
  Widget _row(
    BuildContext context,
    FloorListRow row, {
    required bool narrow,
    String? sentenceOverride,
    bool hideActions = false,
  }) {
    final order = row.order;
    final mark = moved?.call(row);
    final title = order.item.title.trim().isEmpty
        ? order.item.id
        : order.item.title.trim();
    final status = _statusOf(row);
    // The host this item's work runs on when the home placed it on one
    // (multi-host factory design H9, decision 2). A lost or unreachable host
    // says so on the row's sentence.
    final placed = order.placedHost;
    final loss = order.hostLoss;
    final lost = loss != null && loss.host.trim() == placed;
    final unreachable =
        order.unreachableSince != null && placed.isNotEmpty && !lost;
    final warning = rowWarning(
      order.signals,
      asks: row.group == FloorWaitGroup.you,
    );
    // A turn running long says what the item is doing, so it stands in place
    // of the line that would.
    final longTurn = warning?.usual != null;
    final sentence = [
      // A stack row's line (what it merges with, or what the stack is doing)
      // stands in place of the row's own line only: the warnings, host and
      // placement that follow still belong to it.
      if (sentenceOverride != null)
        sentenceOverride
      else if (!longTurn)
        row.nowLine,
      if (row.blockingQueuedLabel.isNotEmpty) row.blockingQueuedLabel,
      // The narrow row has no where column, and two daemons can hold work that
      // reads the same: the sentence names the host instead (F06, F13). A
      // phone's row names it beside the project.
      if (narrow && !phone && showHosts && order.host.isNotEmpty) order.host,
      if (placed.isNotEmpty) 'on $placed',
      if (lost) hostLossWords(loss),
      if (unreachable)
        'unreachable since ${exactTimeLabel(order.unreachableSince!)}',
    ].where((part) => part.trim().isNotEmpty).join(' \u00B7 ');
    final submission = order.item.submission;
    final set = submission == null
        ? null
        : sets
              .where(
                (each) => each.host == order.host && each.id == submission.id,
              )
              .firstOrNull;
    final tail = rowTailOf(
      priority: row.priority,
      finished:
          row.group == FloorWaitGroup.merged ||
          order.item.state == 'closed' ||
          order.item.state == 'discarded',
      moved: mark,
      set: phone || set == null
          ? null
          : RowSet(
              set.title,
              tooltip: 'Show only ${set.title}',
              onTap: onSet == null ? null : () => onSet!(set),
            ),
    );
    final actions = hideActions
        ? const <AskAction>[]
        : actionsFor?.call(context, row) ??
              [
                if (row.action != null)
                  AskAction(
                    row.action!,
                    primary: true,
                    onTap: () => onAct(row),
                  ),
              ];
    final stage = order.stage.index;
    final isSelected =
        selected != null &&
        selected!.host == order.host &&
        selected!.id == order.item.id;
    final isPicked = picked.contains((order.host, order.item.id));
    final statusTip = _statusTip(row);
    Widget outlineView({required bool showTitle}) {
      final outline = workItemOutlineOf(
        order,
        now: _outlineNow(row, statusTip: statusTip, sentence: sentence),
        overview: outlines?.of(order.host, order.item.id),
        holdsUp: row.blockedQueuedCount,
        host: showHosts ? order.host : '',
      );
      return WorkItemOutlineView(outline, status: status, showTitle: showTitle);
    }

    if (phone) {
      final project = order.projectName.trim();
      final where = [
        if (showProjects && project.isNotEmpty) project,
        if (showHosts && order.host.isNotEmpty) order.host,
      ].join(' \u00B7 ');
      return _decorateRow(
        context,
        row,
        PhoneRow(
          status: status,
          title: title,
          sentence: sentence,
          where: where.isEmpty ? null : where,
          age: row.forLabel.isEmpty ? '\u2013' : row.forLabel,
          ageTip: row.since == null ? null : exactTimeLabel(row.since!),
          // An ask's choices, and a paused item's two, are drawn under it; the
          // rest is a swipe away.
          pills:
              !hideActions &&
              !selecting &&
              ((row.group == FloorWaitGroup.you && !row.stopped) ||
                  row.group == FloorWaitGroup.ready ||
                  row.group == FloorWaitGroup.paused),
          actions: selecting
              ? const []
              : (actions.length > 2 ? actions.take(2).toList() : actions),
          allActions: selecting || allActionsFor == null
              ? null
              : (context) => allActionsFor!(context, row),
          onOpen: selecting ? () => onPick?.call(row) : () => onOpen(row),
          statusTip: statusTip,
          tail: tail,
          warning: warning,
          outlineListenable: outlines,
          onHold: outlines == null
              ? null
              : () => unawaited(outlines!.want(order.host, order.item.id)),
          outline: outlines == null
              ? null
              : (context) => outlineView(showTitle: false),
        ),
      );
    }
    final form = column
        ? WorkRowForm.list
        : (narrow ? WorkRowForm.narrow : WorkRowForm.wide);
    final peeked = outlines != null && !(column && isSelected);
    final place = row.queue;
    final numbered = place?.number != null && onMoveQueueRow != null;
    final drag = numbered
        ? (
            host: order.host,
            id: order.item.id,
            number: place!.number!,
            tier: place.tier,
          )
        : null;
    Widget rowWidget = LayoutBuilder(
      builder: (context, constraints) => WorkRow(
        status: status,
        number: numbered ? place!.number : null,
        grip: drag == null
            ? null
            : RankGrip<
                ({String host, String id, int number, FactoryPriority tier})
              >(
                data: drag,
                title: title,
                tooltip: 'Drag to rank this work item',
              ),
        title: title,
        sentence: sentence,
        stage: StageMarker(
          stages: floorStageLabels.length,
          current: stage,
          status: status,
          tooltip: stageWordOf(order.stage),
        ),
        where: showHosts ? order.host : null,
        age: row.forLabel.isEmpty ? '\u2013' : row.forLabel,
        ageTip: row.since == null ? null : exactTimeLabel(row.since!),
        actions: selecting || column
            ? const []
            : (actions.length > 2 ? actions.take(2).toList() : actions),
        menu:
            selecting || !WorkRow.fitsMenu(context, constraints.maxWidth, form)
            ? null
            : menuFor?.call(context, row),
        selected: selecting ? isPicked : isSelected,
        onTap: selecting ? () => onPick?.call(row) : () => onOpen(row),
        form: form,
        statusTip: statusTip,
        peeked: peeked,
        tail: tail,
        warning: warning,
      ),
    );
    if (numbered) {
      final targetNumber = place!.number!;
      rowWidget =
          RankTarget<
            ({String host, String id, int number, FactoryPriority tier})
          >(
            accepts: (data) =>
                data.tier == place.tier &&
                data.host == order.host &&
                data.id != order.item.id,
            onDrop: (data) {
              if (data.number > targetNumber) {
                onMoveQueueRow!(data.id, before: order.item.id);
              } else {
                onMoveQueueRow!(data.id, after: order.item.id);
              }
            },
            child: rowWidget,
          );
    }
    return _decorateRow(
      context,
      row,
      peeked
          ? Peek(
              side: column ? PeekSide.beside : PeekSide.below,
              listenable: outlines,
              onRest: () =>
                  unawaited(outlines!.want(order.host, order.item.id)),
              builder: (context) => outlineView(showTitle: true),
              child: rowWidget,
            )
          : rowWidget,
    );
  }

  /// The outline's line about now: the row's status words, sentence and age,
  /// each once, leaving the status words out when the sentence starts with
  /// them.
  static String _outlineNow(
    FloorListRow row, {
    required String statusTip,
    required String sentence,
  }) {
    final tip = statusTip.trim();
    final said = sentence.trim();
    final parts = <String>[
      if (tip.isNotEmpty && !said.toLowerCase().startsWith(tip.toLowerCase()))
        tip,
      if (said.isNotEmpty) said,
      if (row.forLabel.trim().isNotEmpty) row.forLabel.trim(),
    ];
    return parts.join(' \u00B7 ');
  }

  /// A row while several are picked (W4): a check before it, and the reason
  /// its last bulk hold or release failed beneath it.
  Widget _decorateRow(BuildContext context, FloorListRow row, Widget child) {
    final failure = pickFailure?.call(row);
    if (!selecting && failure == null) return child;
    final e = Ember.of(context);
    Widget out = child;
    if (selecting) {
      final key = (row.order.host, row.order.item.id);
      final isPicked = picked.contains(key);
      final name = row.order.item.title.trim().isEmpty
          ? row.order.item.id
          : row.order.item.title.trim();
      out = Row(
        crossAxisAlignment: CrossAxisAlignment.center,
        children: [
          Padding(
            padding: const EdgeInsets.only(left: Space.s4),
            child: IconBtn(
              isPicked ? Glyphs.checkmark_circle_fill : Glyphs.circle,
              tooltip: isPicked ? 'Unselect $name' : 'Select $name',
              onTap: onPick == null ? null : () => onPick!(row),
            ),
          ),
          Expanded(child: out),
        ],
      );
    }
    if (failure == null) return out;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        out,
        Padding(
          padding: EdgeInsets.fromLTRB(
            selecting ? Space.s32 : Space.s16,
            0,
            Space.s16,
            Space.s8,
          ),
          child: Text(failure, style: e.small.tint(e.err)),
        ),
      ],
    );
  }

  /// One item the Studio could not decode: a row of its own, never the whole
  /// Floor emptied. It says what it is, names the item by its id, and offers
  /// its decoding error on the clipboard.
  Widget _unreadableRow(BuildContext context, FloorUnreadableRow row) {
    final e = Ember.of(context);
    final title = row.title.trim();
    final id = row.id.trim();
    final heading = title.isEmpty ? (id.isEmpty ? 'An item' : id) : title;
    return Surface.flush(
      level: SurfaceLevel.bg,
      bordered: false,
      radius: Radii.bar,
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: Space.s8),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                const Dot(Status.failed, tooltip: 'This item is unreadable'),
                const SizedBox(width: Space.s8),
                Expanded(
                  child: CutText(heading, maxLines: 2, style: e.bodyStrong),
                ),
              ],
            ),
            if (id.isNotEmpty && id != heading) ...[
              const SizedBox(height: Space.s2),
              CutText(id, maxLines: 1, style: e.monoSmall.tint(e.muted)),
            ],
            const SizedBox(height: Space.s8),
            StateMessage.error(
              message: "This item can't be read by this Studio",
              retry: StateAction(
                'Copy details',
                onTap: () => unawaited(
                  Clipboard.setData(ClipboardData(text: row.error)),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// The Floor's one health line (D9): whether the factory is running, how many
/// items' current span is lost and — once a timeline has been read — how much
/// recent time was lost.
///
/// The screen draws it, not the list, so it is present in every state the Floor
/// can be in: an empty floor and a floor whose read failed both still say what
/// the factory is doing. It wraps rather than scrolling sideways at 390 (D10).
class FloorHealthBar extends StatelessWidget {
  const FloorHealthBar({super.key, required this.health});

  final FloorHealthLine health;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final (status, word) = _scheduler(health);
    final parts = <Widget>[
      // A scheduler the bridge said nothing about — or one that is running or
      // waiting as it should — has no word to give: the line says only what
      // matters.
      if (word != null)
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Dot(status, tooltip: 'Scheduler ${word.toLowerCase()}'),
            const SizedBox(width: Space.s6),
            Text(word, style: e.small.tint(status.color(e))),
          ],
        ),
      for (final wait in health.waits) Text(wait, style: e.small.tint(e.muted)),
      // Nothing lost is not a fact worth a place on the line.
      if (health.lostNow > 0)
        Text('Lost now ${health.lostNow}', style: e.monoSmall.tint(e.warn)),
      if (health.hasLostRecent)
        Text(
          'Lost in 12h ${_durationLabel(health.lostRecent)}',
          style: e.monoSmall.tint(e.warn),
        ),
    ];
    if (parts.isEmpty) return const SizedBox.shrink();
    return Wrap(
      spacing: Space.s12,
      runSpacing: Space.s8,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: parts,
    );
  }

  /// The scheduler's dot and its word. A bridge that said nothing about its
  /// scheduler is drawn as unknown, never as a running factory.
  static (Status, String?) _scheduler(FloorHealthLine health) =>
      switch (health.scheduler) {
        'stopped' => (Status.failed, 'Stopped'),
        'stuck' => (Status.failed, 'Stuck'),
        _ => (Status.idle, null),
      };
}

/// A duration as the design system words one: "45m", "8h 23m", "2d 3h".
String _durationLabel(Duration d) {
  final minutes = d.inMinutes.remainder(60);
  if (d.inDays > 0) {
    final hours = d.inHours.remainder(24);
    return hours == 0 ? '${d.inDays}d' : '${d.inDays}d ${hours}h';
  }
  if (d.inHours > 0) {
    return minutes == 0 ? '${d.inHours}h' : '${d.inHours}h ${minutes}m';
  }
  return '${d.inMinutes}m';
}

import '../../model/factory_hold.dart' show heldGroupTitle;
import '../../model/age.dart';
import '../../model/inbox_model.dart' show AskState;
import '../../model/now_model.dart';
import '../kit/kit.dart';
import '../kit/press.dart';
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
    this.spendToday,
    this.onSelect,
    this.actionsFor,
    this.menuFor,
    this.onNewWork,
    this.onOpenFullPage,
    this.onCloseDetail,
    this.beside,
    this.projectFilter,
    this.onClearProject,
  });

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

  /// Today's spend, formatted ("$4.20 today"), or null when no host reported
  /// one.
  final String? spendToday;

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

  /// Opens today's composer, for the header's primary action.
  final VoidCallback? onNewWork;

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
          const Hairline(),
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
                for (final (index, group) in groups.indexed) ...[
                  if (index > 0) const SizedBox(height: Space.s20),
                  KeyedSubtree(
                    key: _keys[group.kind],
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        _heading(context, group),
                        _groupBody(context, group),
                      ],
                    ),
                  ),
                ],
                const SizedBox(height: Space.s32),
              ],
            ),
          ),
        ),
      );

  /// A group's rows: collapsed to nothing when [NowList] hides it, expanding
  /// with a size transition at [Motion.base]. Under Reduce Motion the change
  /// is immediate (design-system §9): an `AnimatedSize` of zero duration
  /// marks itself for layout while it is being laid out, which a frame
  /// rejects.
  Widget _groupBody(BuildContext context, NowGroup group) {
    final duration = Motion.of(context, Motion.base);
    final child = _collapsed.contains(group.kind)
        ? const SizedBox.shrink()
        : Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [for (final entry in group.entries) _row(context, entry)],
          );
    if (duration == Duration.zero) return child;
    return AnimatedSize(
      duration: duration,
      curve: Motion.curve,
      alignment: Alignment.topCenter,
      child: child,
    );
  }

  /// The header (D8): the title, the summary sentence, today's spend and the
  /// primary *New work item*.
  Widget _header(BuildContext context) {
    final e = Ember.of(context);
    final title = Text('Now', style: e.heading);
    final summary = _summary(context);
    final spend = widget.spendToday;
    final action = Btn.primary('New work item', onTap: widget.onNewWork);
    final project = widget.projectFilter;
    final filter = project == null
        ? null
        : Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Flexible(child: Pill('Project: $project')),
              IconBtn(
                Glyphs.xmark,
                tooltip: 'Show every project',
                onTap: widget.onClearProject,
              ),
            ],
          );
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s20,
        vertical: Space.s12,
      ),
      child: LayoutBuilder(
        builder: (context, constraints) {
          if (constraints.maxWidth < Layout.narrow) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Wrap(
                  spacing: Space.s12,
                  runSpacing: Space.s4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    title,
                    if (spend != null) Text(spend, style: e.mono.tint(e.muted)),
                  ],
                ),
                const SizedBox(height: Space.s4),
                summary,
                ?filter,
                const SizedBox(height: Space.s12),
                Align(alignment: Alignment.centerLeft, child: action),
              ],
            );
          }
          return Row(
            children: [
              title,
              const SizedBox(width: Space.s20),
              Expanded(
                child: Wrap(
                  spacing: Space.s12,
                  runSpacing: Space.s4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [summary, ?filter],
                ),
              ),
              if (spend != null) ...[
                const SizedBox(width: Space.s16),
                Text(spend, style: e.mono.tint(e.muted)),
              ],
              const SizedBox(width: Space.s12),
              action,
            ],
          );
        },
      ),
    );
  }

  /// `nowSummary` in `small`: the needs-you and stopped counts are
  /// `bodyStrong` and links that scroll to their group.
  Widget _summary(BuildContext context) {
    final e = Ember.of(context);
    final summary = nowSummary(widget.groups);
    if (summary.isEmpty) return const SizedBox.shrink();
    final parts = summary.split(' · ');
    final needs = _count(NowGroupKind.needsYou);
    final stopped = _count(NowGroupKind.stopped);
    final needsIndex = needs > 0 ? 0 : -1;
    final stoppedIndex = stopped > 0 ? (needs > 0 ? 1 : 0) : -1;
    final children = <Widget>[];
    for (var i = 0; i < parts.length; i++) {
      if (i > 0) {
        children.add(Text('·', style: e.small.tint(e.muted)));
      }
      final part = parts[i];
      final kind = i == needsIndex
          ? NowGroupKind.needsYou
          : i == stoppedIndex
          ? NowGroupKind.stopped
          : null;
      if (kind == null) {
        children.add(Text(part, style: e.small.tint(e.muted)));
      } else {
        children.add(
          Press(
            onTap: () => _scrollTo(kind),
            builder: (context, state) => Text(
              part,
              style: e.bodyStrong.tint(
                state.hovered ? e.accent : nowGroupColour(e, kind),
              ),
            ),
          ),
        );
      }
    }
    return Wrap(
      spacing: Space.s6,
      runSpacing: Space.s4,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: children,
    );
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
              child: Text(
                label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.label.tint(colour),
              ),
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

  Widget _row(BuildContext context, NowEntry entry) {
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
    return KeyedSubtree(
      key: rowKey,
      child: LayoutBuilder(
        builder: (context, constraints) => WorkRow(
          status: status,
          title: entry.title,
          sentence: nowSentenceOf(entry),
          stage: stage == null
              ? null
              : StageMarker(
                  stages: entry.stages,
                  current: stage,
                  status: status,
                  tooltip: tooltip,
                ),
          where: entry.where,
          age: since == null ? '' : relativeAge(since, widget.now),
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
          onTap: () {
            _focus.requestFocus();
            widget.onSelect?.call(entry);
          },
          form: constraints.maxWidth < Layout.narrow
              ? WorkRowForm.narrow
              : WorkRowForm.wide,
        ),
      ),
    );
  }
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

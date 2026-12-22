import '../../model/age.dart';
import '../../model/now_model.dart';
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import '../kit/press.dart';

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
    this.onAnswer,
    this.onNewWork,
  });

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

  /// Answers a two-choice ask inline.
  final AnswerAsk? onAnswer;

  /// Opens today's composer, for the header's primary action.
  final VoidCallback? onNewWork;

  @override
  State<NowList> createState() => _NowListState();
}

class _NowListState extends State<NowList> {
  /// One key per group, so a header link can scroll to it.
  final _keys = {for (final kind in NowGroupKind.values) kind: GlobalKey()};

  /// The groups whose rows are hidden.
  final _collapsed = <NowGroupKind>{};

  @override
  void initState() {
    super.initState();
    _collapsed.add(NowGroupKind.doneToday);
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
    return Center(
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: Layout.pageList),
        child: SingleChildScrollView(
          key: const PageStorageKey<String>('now-list'),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _header(context),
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
  }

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
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s20,
        Space.s16,
        Space.s20,
        Space.s12,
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
                const SizedBox(height: Space.s12),
                Align(alignment: Alignment.centerLeft, child: action),
              ],
            );
          }
          return Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    title,
                    const SizedBox(height: Space.s4),
                    summary,
                  ],
                ),
              ),
              if (spend != null) ...[
                const SizedBox(width: Space.s16),
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Text(spend, style: e.mono.tint(e.muted)),
                ),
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
              style: e.bodyStrong.tint(state.hovered ? e.accent : e.fg),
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
    final title = _titleOf(group.kind);
    final colour = _colourOf(e, group.kind);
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
    final status = _statusOf(entry.kind);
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
    return LayoutBuilder(
      builder: (context, constraints) => WorkRow(
        status: status,
        title: entry.title,
        sentence: entry.sentence,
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
        actions: _actions(entry),
        selected: selected,
        onTap: () => widget.onSelect?.call(entry),
        form: constraints.maxWidth < Layout.narrow
            ? WorkRowForm.narrow
            : WorkRowForm.wide,
      ),
    );
  }

  /// A row's inline actions (D6): a needs-you row with an ask of at most two
  /// choices shows them; one with more choices offers *Answer*, which selects
  /// the row. A stopped row shows the item's retry actions as the work-item
  /// screen offers them, primary first. Running and done rows show none.
  List<AskAction> _actions(NowEntry entry) {
    final ask = entry.ask;
    if (entry.kind == NowGroupKind.needsYou) {
      if (ask == null) return const [];
      if (ask.actions.isEmpty || ask.actions.length > 2) {
        return [
          AskAction(
            'Answer',
            primary: true,
            onTap: () => widget.onSelect?.call(entry),
          ),
        ];
      }
      return [
        for (final action in ask.actions)
          AskAction(
            action.label,
            primary: action.primary,
            note: action.note,
            onTap: () => widget.onAnswer?.call(ask, action),
          ),
      ];
    }
    if (entry.kind == NowGroupKind.stopped) {
      if (ask == null) return const [];
      final ordered = [
        ...ask.actions.where((action) => action.primary),
        ...ask.actions.where((action) => !action.primary),
      ];
      return [
        for (final action in ordered.take(2))
          AskAction(
            action.label,
            primary: action.primary,
            note: action.note,
            onTap: () => widget.onSelect?.call(entry),
          ),
      ];
    }
    return const [];
  }

  static String _titleOf(NowGroupKind kind) => switch (kind) {
    NowGroupKind.needsYou => 'Needs you',
    NowGroupKind.stopped => 'Stopped',
    NowGroupKind.running => 'Running',
    NowGroupKind.ready => 'Ready to merge',
    NowGroupKind.doneToday => 'Done today',
  };

  static Color _colourOf(Ember e, NowGroupKind kind) => switch (kind) {
    NowGroupKind.needsYou => e.warn,
    NowGroupKind.stopped => e.err,
    NowGroupKind.running => e.active,
    NowGroupKind.ready => e.ok,
    NowGroupKind.doneToday => e.muted,
  };

  static Status _statusOf(NowGroupKind kind) => switch (kind) {
    NowGroupKind.needsYou => Status.needsYou,
    NowGroupKind.stopped => Status.failed,
    NowGroupKind.running => Status.running,
    NowGroupKind.ready => Status.ready,
    NowGroupKind.doneToday => Status.idle,
  };
}

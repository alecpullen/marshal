import 'dart:async';

import '../../model/floor_seen_model.dart' show MovedMark;
import '../../model/age.dart';
import '../../model/nav_model.dart' show projectName;
import '../../model/now_model.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../../model/work_item_outline.dart';
import '../kit/kit.dart';
import '../shared/new_menu.dart';
import '../kit/press.dart';
import '../shared/phone_filters_sheet.dart';
import '../shared/phone_row.dart';
import '../shared/work_item_outline_view.dart';
import '../shared/work_row_parts.dart';
import 'now_list.dart';

/// Now on a phone (Studio redesign D15–D17): a large title, the summary, the
/// filter button and the same groups as desktop, as rows from edge to edge.
class NowPhoneList extends StatefulWidget {
  const NowPhoneList({
    super.key,
    required this.groups,
    required this.now,
    required this.actionsFor,
    required this.allActionsFor,
    required this.hosts,
    required this.projects,
    required this.onHost,
    required this.onProject,
    this.host,
    this.project,
    this.downHosts = const [],
    this.showNeeds = false,
    this.empty = false,
    this.staleAge,
    this.spendToday,
    this.state,
    this.onSelect,
    this.onNewWork,
    this.onTriage,
    this.triageCount = 0,
    this.mode = 'list',
    this.onMode,
    this.triage,
    this.moved,
    this.outlines,
    this.statuses = const {},
  });

  /// Reads the overviews a work-item row's held outline adds.
  final OutlineReader? outlines;

  /// The bridge's derived status for each host and item, which says what an
  /// item holds up.
  final Map<(String, String), FactoryItemStatus> statuses;

  /// The *Moved* mark of a row's item.
  final MovedMark? Function(NowEntry entry)? moved;

  /// The groups as filtered.
  final List<NowGroup> groups;

  final DateTime now;
  final List<AskAction> Function(BuildContext context, NowEntry entry)
  actionsFor;
  final List<AskAction> Function(BuildContext context, NowEntry entry)
  allActionsFor;

  /// What the filter sheet offers, and what it is narrowed to.
  final List<String> hosts;
  final List<(String, String)> projects;
  final String? host;
  final String? project;
  final ValueChanged<String?> onHost;
  final ValueChanged<String?> onProject;

  /// The hosts that are not answering, named in the summary.
  final List<String> downHosts;

  final bool showNeeds;
  final bool empty;
  final String? staleAge;
  final String? spendToday;

  /// A state that stands in for the list (§7).
  final Widget? state;

  final ValueChanged<NowEntry>? onSelect;
  final VoidCallback? onNewWork;

  /// Opens Now's deck at its first card (T3), offered when [triageCount] is
  /// more than one.
  final VoidCallback? onTriage;
  final int triageCount;

  /// The device's choice of Now's view on a phone: 'list' or 'triage' (T3).
  final String mode;
  final ValueChanged<String>? onMode;

  /// Now's Triage view, when [mode] is 'triage'.
  final Widget? triage;

  @override
  State<NowPhoneList> createState() => _NowPhoneListState();
}

class _NowPhoneListState extends State<NowPhoneList> {
  final _collapsed = <NowGroupKind>{NowGroupKind.doneToday};
  final _needs = GlobalKey();

  /// What moves as rows come, go and change group.
  late final _changes = RowChanges(onSettled: () => setState(() {}));

  @override
  void initState() {
    super.initState();
    if (widget.showNeeds) _showNeeds();
  }

  @override
  void didUpdateWidget(NowPhoneList old) {
    super.didUpdateWidget(old);
    if (widget.showNeeds && !old.showNeeds) _showNeeds();
  }

  /// `?show=needs` (D9): *Needs you* alone is open, and on screen.
  void _showNeeds() {
    _collapsed
      ..addAll(NowGroupKind.values)
      ..remove(NowGroupKind.needsYou);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final target = _needs.currentContext;
      if (!mounted || target == null) return;
      Scrollable.ensureVisible(target);
    });
  }

  /// Every project the entries name; a row names its own when there is more
  /// than one.
  Set<String> get _named => {
    for (final group in widget.groups)
      for (final entry in group.entries) ?nowProjectOf(entry),
  };

  Set<String> get _hostsNamed => {
    for (final group in widget.groups)
      for (final entry in group.entries) entry.host,
  };

  @override
  Widget build(BuildContext context) {
    final state = widget.state;
    final many = _named.length > 1;
    final manyHosts = _hostsNamed.length > 1;
    final goThrough = widget.onTriage != null && widget.triageCount > 1
        ? widget.groups.any(
                (group) =>
                    group.kind == NowGroupKind.needsYou &&
                    group.entries.isNotEmpty,
              )
              ? NowGroupKind.needsYou
              : NowGroupKind.stopped
        : null;
    return LargeTitleScaffold(
      title: 'Now',
      scrollKey: const PageStorageKey<String>('now-list'),
      actions: [
        // The shell's scope ends the row with New; alone, the page offers
        // what it was given.
        if (NewScope.maybeOf(context) == null)
          if (widget.onNewWork case final newWork?)
            NewButton([newWorkItemChoice(newWork)], large: true),
      ],
      slivers: [
        SliverToBoxAdapter(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: state != null
                ? [_inset(state)]
                : [
                    _summary(context),
                    if (widget.onMode != null) _modeTabs(context),
                    if (widget.mode == 'triage')
                      widget.triage ?? const SizedBox.shrink()
                    else ...[
                      _filterLine(context),
                      if (widget.staleAge case final age?)
                        _inset(
                          StateMessage.stale(
                            age: age,
                            detail:
                                'The fleet has not answered; this is what it '
                                'last said.',
                          ),
                        ),
                      if (widget.empty ||
                          !widget.groups.any(
                            (group) =>
                                group.kind == NowGroupKind.needsYou ||
                                group.kind == NowGroupKind.stopped,
                          ))
                        _inset(
                          const StateMessage.empty(
                            message: 'Nothing needs you',
                          ),
                        ),
                      ..._changes.draw(
                        context,
                        [
                          for (final group in widget.groups)
                            _group(
                              context,
                              group,
                              many: many,
                              hosts: manyHosts,
                              goThrough: group.kind == goThrough,
                            ),
                        ],
                        scope: (
                          widget.host,
                          widget.project,
                          widget.downHosts.join(','),
                        ),
                        still: widget.staleAge != null,
                      ),
                      const SizedBox(height: Space.s32),
                    ],
                  ],
          ),
        ),
      ],
    );
  }

  Widget _inset(Widget child) => Padding(
    padding: const EdgeInsets.symmetric(
      horizontal: Space.s16,
      vertical: Space.s8,
    ),
    child: child,
  );

  Widget _modeTabs(BuildContext context) => Padding(
    padding: const EdgeInsets.fromLTRB(Space.s16, Space.s8, Space.s16, 0),
    child: Tabs(
      tabs: const [TabItem('List'), TabItem('Triage')],
      index: widget.mode == 'triage' ? 1 : 0,
      onChanged: (index) => widget.onMode?.call(index == 1 ? 'triage' : 'list'),
    ),
  );

  /// "3 need you · 1 stopped · 4 running · build-arm down", each part in its
  /// group's colour.
  Widget _summary(BuildContext context) {
    final e = Ember.of(context);
    final said = nowSummary(widget.groups);
    final parts = <(String, Color, bool)>[
      if (said.isNotEmpty)
        for (final part in said.split(' \u00B7 '))
          if (part.endsWith('need you'))
            (part, e.warn, true)
          else if (part.endsWith('stopped'))
            (part, e.err, true)
          else
            (part, e.muted, false),
      for (final host in widget.downHosts) ('$host down', e.err, false),
    ];
    if (parts.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: Space.s16),
      child: Text.rich(
        TextSpan(
          children: [
            for (final (index, (words, colour, strong)) in parts.indexed) ...[
              if (index > 0)
                TextSpan(text: ' \u00B7 ', style: e.small.tint(e.muted)),
              ...emphasis(strong ? '**$words**' : words, e.small.tint(colour)),
            ],
          ],
        ),
      ),
    );
  }

  Widget _filterLine(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s16, Space.s8, Space.s16, 0),
      child: Row(
        children: [
          Expanded(
            child: Align(
              alignment: Alignment.centerLeft,
              child: PhoneFilters(
                hosts: widget.hosts,
                projects: widget.projects,
                host: widget.host,
                project: widget.project,
                onHost: widget.onHost,
                onProject: widget.onProject,
              ),
            ),
          ),
          if (widget.spendToday case final spend?)
            Text(spend, style: e.mono.tint(e.muted)),
        ],
      ),
    );
  }

  MotionGroup _group(
    BuildContext context,
    NowGroup group, {
    required bool many,
    required bool hosts,
    bool goThrough = false,
  }) {
    final e = Ember.of(context);
    final folded = _collapsed.contains(group.kind);
    return MotionGroup(
      group.kind,
      move: groupMoveOf(group),
      open: !folded,
      heading: Column(
        key: group.kind == NowGroupKind.needsYou ? _needs : null,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Expanded(
                child: Press(
                  onTap: () => setState(
                    () => folded
                        ? _collapsed.remove(group.kind)
                        : _collapsed.add(group.kind),
                  ),
                  builder: (context, state) => Padding(
                    padding: EdgeInsets.fromLTRB(
                      Space.s16,
                      Space.s16,
                      Space.s8,
                      Space.s6,
                    ),
                    child: Row(
                      children: [
                        Text(
                          nowGroupTitle(group.kind),
                          style: e.label.tint(nowGroupColour(e, group.kind)),
                        ),
                        const SizedBox(width: Space.s6),
                        Text(
                          '${group.entries.length}',
                          style: e.caption.tint(e.muted),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
              if (goThrough)
                Padding(
                  padding: const EdgeInsets.only(right: Space.s16),
                  child: Press(
                    onTap: widget.onTriage,
                    semanticLabel: 'Go through ${widget.triageCount}',
                    builder: (context, state) => Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: Space.s4,
                        vertical: Space.s4,
                      ),
                      child: Text(
                        'Go through ${widget.triageCount}',
                        style: e.body.tint(e.accent),
                      ),
                    ),
                  ),
                ),
            ],
          ),
          if (!folded) const Hairline(),
        ],
      ),
      items: [
        for (final entry in group.entries)
          _row(context, entry, many: many, hosts: hosts),
      ],
    );
  }

  MotionRow _row(
    BuildContext context,
    NowEntry entry, {
    required bool many,
    required bool hosts,
  }) {
    final project = many ? nowProjectOf(entry) : null;
    final since = entry.since;
    final status = nowStatusOf(entry.kind);
    final parts = nowRowParts(entry, nowSentenceOf(entry), widget.moved);
    final order = entry.order;
    final age = since == null ? '' : relativeAge(since, widget.now);
    final outlineNow = order == null
        ? ''
        : nowOutlineNow(status: status, sentence: parts.sentence, age: age);
    return MotionRow(
      (entry.host, entry.id),
      move: rowMoveOf(entry.merge),
      PhoneRow(
        status: status,
        title: entry.title,
        sentence: parts.sentence,
        tail: parts.tail,
        warning: parts.warning,
        where: project == null
            ? null
            : hosts
            ? '$project \u00B7 ${entry.host}'
            : project,
        age: age,
        ageTip: since == null ? null : exactTimeLabel(since),
        // An ask's choices are drawn under it; everything else is a swipe away.
        pills:
            entry.kind == NowGroupKind.needsYou ||
            entry.kind == NowGroupKind.ready,
        actions: widget.actionsFor(context, entry),
        allActions: (context) => widget.allActionsFor(context, entry),
        onOpen: () => widget.onSelect?.call(entry),
        outlineListenable: order == null ? null : widget.outlines,
        onHold: order == null || widget.outlines == null
            ? null
            : () => unawaited(widget.outlines!.want(order.host, order.item.id)),
        outline: order == null
            ? null
            : (context) {
                final outline = workItemOutlineOf(
                  order,
                  now: outlineNow,
                  overview: widget.outlines?.of(order.host, order.item.id),
                  holdsUp:
                      widget
                          .statuses[(order.host, order.item.id)]
                          ?.blockedQueuedCount ??
                      0,
                  host: hosts ? order.host : '',
                );
                return WorkItemOutlineView(
                  outline,
                  status: status,
                  showTitle: false,
                );
              },
      ),
    );
  }
}

/// The name of the project [entry] belongs to, or null when none is known.
String? nowProjectOf(NowEntry entry) {
  final order = entry.order;
  if (order != null) {
    final name = order.projectName.trim();
    return name.isEmpty ? null : name;
  }
  final ask = entry.ask;
  final root = (ask?.project.trim().isNotEmpty ?? false)
      ? ask!.project.trim()
      : ask?.thread?.project.trim() ?? '';
  return root.isEmpty ? null : projectName(root);
}

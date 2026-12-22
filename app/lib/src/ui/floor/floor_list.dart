import 'dart:async';

import 'package:flutter/services.dart';

import '../../model/floor_list_model.dart';
import '../../model/floor_model.dart' show FloorUnreadableRow, hostLossWords;
import '../../model/floor_seen_model.dart' show MovedMark;
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../factory/priority_control.dart';
import '../kit/kit.dart';
import 'floor_wait.dart';

/// The key the narrow list gives the group that holds the worker rack, so a
/// folded Workers group stays folded like any other.
const floorWorkersGroupKey = 'workers';

/// The Floor's attention list (floor-attention spec D1, D3, D4, D9, D10): a
/// heading per group, a table line per item at and above `Layout.narrow`, and
/// a full-width card per item below it.
///
/// The list draws; it decides nothing. Which group a row is in, how long it has
/// waited and what to call its action were all worked out by
/// `floorListGroups`, and the parties it waits on came from the bridge.
class FloorList extends StatelessWidget {
  const FloorList({
    super.key,
    required this.groups,
    required this.grouping,
    required this.folded,
    required this.onOpen,
    required this.onAct,
    required this.onGrouping,
    required this.onToggleGroup,
    this.showHosts = false,
    this.rowKey,
    this.workers,
    this.moved,
  });

  /// The groups, already ordered by the grouping in force.
  final List<FloorListGroup> groups;

  final FloorGrouping grouping;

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

  /// The row's primary action. It opens the item at its ask (D3): the `AskCard`
  /// stays the only way an ask is answered, so a row never answers one.
  final void Function(FloorListRow row) onAct;

  final ValueChanged<FloorGrouping> onGrouping;

  final ValueChanged<String> onToggleGroup;

  /// The worker rack. At and above `Layout.narrow` the Floor keeps it under
  /// the list; below, it folds into a "Workers" group at the end.
  final Widget? workers;

  /// The `Moved` mark a row draws, when its item changed while the person
  /// was not looking (spec B.2).
  final MovedMark? Function(FloorListRow row)? moved;

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final width = constraints.maxWidth;
        final narrow = width < Layout.narrow;
        final wide = width >= Layout.medium;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            _groupingControl(context, narrow: narrow),
            const SizedBox(height: Space.s12),
            for (final group in groups)
              _group(context, group, narrow: narrow, wide: wide),
            if (narrow && workers != null) _workers(context),
          ],
        );
      },
    );
  }

  /// Group by, as three choices (D4). The kit has no choice chip — `Pill` is a
  /// fact and `Segments` is a progress bar — so the choices are `Btn`s, the
  /// current one [Btn.selected] rather than primary: the screen's one primary
  /// action is elsewhere, and a choice must not compete with it.
  Widget _groupingControl(BuildContext context, {required bool narrow}) {
    Widget chip(FloorGrouping value, String label) {
      final button = Btn(
        label,
        onTap: () => onGrouping(value),
        selected: value == grouping,
      );
      if (!narrow) return button;
      // A touch target is 44: the button stretches to it rather than the row
      // offering a sliver of itself.
      return SizedBox(height: Sizes.touch, child: button);
    }

    return Wrap(
      spacing: Space.s8,
      runSpacing: Space.s8,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        Text(
          'Group by',
          style: Ember.of(context).label.tint(Ember.of(context).muted),
        ),
        chip(FloorGrouping.waitingOn, 'Waiting on'),
        chip(FloorGrouping.programme, 'Programme'),
        chip(FloorGrouping.stage, 'Stage'),
      ],
    );
  }

  /// A group: its heading, then its rows unless it is folded.
  Widget _group(
    BuildContext context,
    FloorListGroup group, {
    required bool narrow,
    required bool wide,
  }) {
    final isFolded = folded.contains(group.key);
    final programme = group.key.startsWith(programmeKeyPrefix);
    return Column(
      key: ValueKey(group.key),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        _heading(context, group, folded: isFolded),
        if (programme && !isFolded) _programmeLines(context, group),
        if (!isFolded)
          // A programme's rows sit under its own lines; every other group's
          // rows follow its heading directly.
          Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              for (final row in group.rows)
                KeyedSubtree(
                  key:
                      rowKey?.call(row) ??
                      ValueKey((row.order.host, row.order.item.id)),
                  child: narrow
                      ? _narrowRow(context, row)
                      : _wideRow(context, row, wide: wide),
                ),
              for (final row in group.unreadable) _unreadableRow(context, row),
            ],
          ),
      ],
    );
  }

  /// The worker rack as the narrow list's last group (D3's rack, D10's fold).
  Widget _workers(BuildContext context) {
    final isFolded = folded.contains(floorWorkersGroupKey);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        _workersHeading(context, folded: isFolded),
        if (!isFolded) workers!,
      ],
    );
  }

  Widget _workersHeading(BuildContext context, {required bool folded}) {
    final e = Ember.of(context);
    return Surface.flush(
      level: SurfaceLevel.bg,
      bordered: false,
      radius: Radii.bar,
      onTap: () => onToggleGroup(floorWorkersGroupKey),
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: Sizes.touch),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.center,
          children: [
            Icon(
              folded ? Glyphs.chevron_right : Glyphs.chevron_down,
              size: Sizes.iconRow,
              color: e.muted,
            ),
            const SizedBox(width: Space.s8),
            Expanded(
              child: Text(
                'Workers',
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.bodyStrong.tint(e.muted),
              ),
            ),
          ],
        ),
      ),
    );
  }

  /// A group's heading: a 44-tall button with a chevron, the title in the
  /// group's status colour and how many rows it holds (D3, D10).
  Widget _heading(
    BuildContext context,
    FloorListGroup group, {
    required bool folded,
  }) {
    final e = Ember.of(context);
    final colour = _groupColour(context, group);
    return Surface.flush(
      level: SurfaceLevel.bg,
      bordered: false,
      radius: Radii.bar,
      onTap: () => onToggleGroup(group.key),
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: Sizes.touch),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.center,
          children: [
            Icon(
              folded ? Glyphs.chevron_right : Glyphs.chevron_down,
              size: Sizes.iconRow,
              color: e.muted,
            ),
            const SizedBox(width: Space.s8),
            Flexible(
              child: Text(
                group.title,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: colour == null
                    ? e.bodyStrong
                    : e.bodyStrong.tint(colour),
              ),
            ),
            const SizedBox(width: Space.s6),
            Text('${group.count}', style: e.monoSmall.tint(e.muted)),
          ],
        ),
      ),
    );
  }

  /// A group's colour, or null for the default: only the Waiting on grouping's
  /// headings are coloured by the party that has the next move.
  ///
  /// A Programme or Stage heading holds rows waiting on several parties, so
  /// colouring it by whichever row happens to sort first would call a
  /// mostly-running stage amber on the strength of its oldest item. Checks
  /// keeps the default rather than a terminal blue, which the design system
  /// keeps to the terminal widget.
  Color? _groupColour(BuildContext context, FloorListGroup group) {
    if (grouping != FloorGrouping.waitingOn) return null;
    if (group.rows.isEmpty) return null;
    final e = Ember.of(context);
    return switch (group.rows.first.group) {
      FloorWaitGroup.you => e.warn,
      FloorWaitGroup.working => e.active,
      FloorWaitGroup.ready ||
      FloorWaitGroup.checks ||
      FloorWaitGroup.queued ||
      FloorWaitGroup.merged => null,
    };
  }

  /// A programme's own lines (D4): one dot per member in position order, each
  /// in its party's colour, then "{merged} of {size} merged" and the line that
  /// names what blocks it.
  Widget _programmeLines(BuildContext context, FloorListGroup group) {
    final e = Ember.of(context);
    final blocked = group.blockerLine;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (group.progress.isNotEmpty)
            // A wrapper rather than a bar: at 20 members, or at a doubled text
            // scale, dots wrap instead of overflowing (D10).
            Wrap(
              spacing: Space.s4,
              runSpacing: Space.s4,
              children: [
                for (final party in group.progress)
                  Dot(waitStatus(party), tooltip: waitWord(party)),
              ],
            ),
          if (group.mergedLine != null) ...[
            const SizedBox(height: Space.s6),
            Text(group.mergedLine!, style: e.small.tint(e.muted)),
          ],
          if (blocked != null) ...[
            const SizedBox(height: Space.s6),
            // It wraps: a programme's title can be long and 390 is not.
            Text(blocked, style: e.small.tint(e.warn)),
          ],
        ],
      ),
    );
  }

  /// One table line (D3, D10's wide and medium layouts): the status, the item
  /// with its programme and Now lines, the stage, the age and one control.
  Widget _wideRow(
    BuildContext context,
    FloorListRow row, {
    required bool wide,
  }) {
    final e = Ember.of(context);
    final order = row.order;
    final mark = moved?.call(row);
    final showStatusWord = grouping != FloorGrouping.waitingOn;
    final title = order.item.title.trim().isEmpty
        ? order.item.id
        : order.item.title.trim();
    // The rows the person acts on: those waiting on them, and those only
    // waiting for their merge.
    final you =
        row.group == FloorWaitGroup.you || row.group == FloorWaitGroup.ready;
    // The line under the title: the programme, and — when the floor shows more
    // than one host — the host this item lives on (F06), and the host its
    // work runs on when the home placed it on one (multi-host factory design
    // H9, decision 2). A lost or unreachable host says so on the same line.
    final placed = order.placedHost;
    final loss = order.hostLoss;
    final lost = loss != null && loss.host.trim() == placed;
    final unreachable =
        order.unreachableSince != null && placed.isNotEmpty && !lost;
    final secondary = [
      if (row.programmeLine.isNotEmpty) row.programmeLine,
      if (placed.isNotEmpty)
        'on $placed'
      else if (showHosts)
        'on ${order.host}',
      if (lost) hostLossWords(loss),
      if (unreachable)
        'unreachable since ${exactTimeLabel(order.unreachableSince!)}',
    ].join(' · ');
    // A `Surface` with no padding is the kit's row: it owns the hover fill,
    // the pointer cursor and the focus ring the whole line answers to (D3 makes
    // the whole row the tap target).
    return Surface.flush(
      level: SurfaceLevel.bg,
      bordered: false,
      radius: Radii.bar,
      onTap: () => onOpen(row),
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: Sizes.row),
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: Space.s8),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              if (showStatusWord)
                Expanded(flex: 3, child: FloorWaitLabel(row.group))
              else
                FloorWaitLabel(row.group, showWord: false),
              const SizedBox(width: Space.s8),
              Expanded(
                flex: 10,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    _titleLine(context, row, title, maxLines: 1),
                    if (mark != null) ...[
                      const SizedBox(height: Space.s6),
                      Align(
                        alignment: Alignment.centerLeft,
                        child: Pill(
                          mark.label,
                          mono: true,
                          tooltip: mark.tooltip,
                        ),
                      ),
                    ],
                    if (secondary.isNotEmpty)
                      Text(
                        secondary,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.small.tint(e.faint),
                      ),
                    Tip(
                      message: row.nowLine,
                      child: Text(
                        row.nowLine,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.small.tint(e.muted),
                      ),
                    ),
                    if (row.blockingQueuedLabel.isNotEmpty)
                      Text(
                        row.blockingQueuedLabel,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.small.tint(e.warn),
                      ),
                    // Medium folds the stage column in under the title (D10).
                    if (!wide) ...[
                      const SizedBox(height: Space.s6),
                      _strip(context, row, compact: false),
                    ],
                  ],
                ),
              ),
              const SizedBox(width: Space.s12),
              if (wide) ...[
                Expanded(flex: 6, child: _strip(context, row, compact: false)),
                const SizedBox(width: Space.s12),
              ],
              Expanded(
                flex: 2,
                child: Align(
                  alignment: Alignment.centerRight,
                  child: _forLabel(context, row),
                ),
              ),
              const SizedBox(width: Space.s12),
              Expanded(
                flex: 3,
                child: Align(
                  alignment: Alignment.centerRight,
                  child: you
                      ? Btn(row.action ?? 'Open', onTap: () => onAct(row))
                      : IconBtn(
                          Glyphs.chevron_right,
                          tooltip: 'Open $title',
                          onTap: () => onOpen(row),
                        ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// One full-width card (D10's narrow layout): status and age, the title, the
  /// programme, Now and the stage, then — for an item waiting on you — its
  /// action as a 44-tall full-width button.
  Widget _narrowRow(BuildContext context, FloorListRow row) {
    final e = Ember.of(context);
    final order = row.order;
    final mark = moved?.call(row);
    final showStatusWord = grouping != FloorGrouping.waitingOn;
    final title = order.item.title.trim().isEmpty
        ? order.item.id
        : order.item.title.trim();
    // The rows the person acts on: those waiting on them, and those only
    // waiting for their merge.
    final you =
        row.group == FloorWaitGroup.you || row.group == FloorWaitGroup.ready;
    // The line under the title, as the wide row words it.
    final placed = order.placedHost;
    final loss = order.hostLoss;
    final lost = loss != null && loss.host.trim() == placed;
    final unreachable =
        order.unreachableSince != null && placed.isNotEmpty && !lost;
    final secondary = [
      if (row.programmeLine.isNotEmpty) row.programmeLine,
      if (placed.isNotEmpty)
        'on $placed'
      else if (showHosts)
        'on ${order.host}',
      if (lost) hostLossWords(loss),
      if (unreachable)
        'unreachable since ${exactTimeLabel(order.unreachableSince!)}',
    ].join(' · ');
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Surface(
        onTap: () => onOpen(row),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            Row(
              children: [
                Expanded(
                  child: showStatusWord
                      ? FloorWaitLabel(row.group)
                      : Row(
                          children: [
                            FloorWaitLabel(row.group, showWord: false),
                            const SizedBox(width: Space.s6),
                            Expanded(
                              child: _titleLine(
                                context,
                                row,
                                title,
                                maxLines: 2,
                              ),
                            ),
                          ],
                        ),
                ),
                if (row.forLabel.isNotEmpty) ...[
                  const SizedBox(width: Space.s8),
                  _forLabel(context, row),
                ],
              ],
            ),
            if (showStatusWord) ...[
              const SizedBox(height: Space.s8),
              _titleLine(context, row, title, maxLines: 2),
            ],
            if (mark != null) ...[
              const SizedBox(height: Space.s6),
              Align(
                alignment: Alignment.centerLeft,
                child: Pill(mark.label, mono: true, tooltip: mark.tooltip),
              ),
            ],
            if (secondary.isNotEmpty) ...[
              const SizedBox(height: Space.s4),
              Text(
                secondary,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: e.small.tint(e.faint),
              ),
            ],
            const SizedBox(height: Space.s6),
            Text(
              row.nowLine,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: e.reading.tint(e.muted),
            ),
            if (row.blockingQueuedLabel.isNotEmpty) ...[
              const SizedBox(height: Space.s6),
              Text(
                row.blockingQueuedLabel,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: e.small.tint(e.warn),
              ),
            ],
            const SizedBox(height: Space.s8),
            _strip(context, row, compact: true),
            if (you) ...[
              const SizedBox(height: Space.s12),
              // Drawn full width at the 44 touch height, not merely given a 44
              // tap area around a 28-tall control (D10).
              ConstrainedBox(
                constraints: const BoxConstraints(minHeight: Sizes.touch),
                child: Btn(
                  row.action ?? 'Open',
                  onTap: () => onAct(row),
                  expand: true,
                ),
              ),
            ],
          ],
        ),
      ),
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
                  child: Text(
                    heading,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: e.bodyStrong,
                  ),
                ),
              ],
            ),
            if (id.isNotEmpty && id != heading) ...[
              const SizedBox(height: Space.s2),
              Text(
                id,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.monoSmall.tint(e.muted),
              ),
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

  /// The title with its quiet priority chip beside it (factory queue priority
  /// D8), on every row that is not terminal: an item that finished or was
  /// thrown away keeps no priority a person could still act on. The pill is
  /// only drawn when the tier is notable, so an unprioritized row is unchanged.
  Widget _titleLine(
    BuildContext context,
    FloorListRow row,
    String title, {
    required int maxLines,
  }) {
    final e = Ember.of(context);
    final priority = row.order.priority;
    final terminal =
        row.group == FloorWaitGroup.merged ||
        switch (row.order.item.state) {
          'stopped' || 'closed' || 'discarded' => true,
          _ => false,
        };
    final text = Text(
      title,
      maxLines: maxLines,
      overflow: TextOverflow.ellipsis,
      style: e.bodyStrong,
    );
    if (terminal || !priority.isNotable) return text;
    return Wrap(
      spacing: Space.s8,
      runSpacing: Space.s4,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [text, PriorityPill(priority)],
    );
  }

  /// The item's stage. Below `Layout.narrow` it is compact — the bar plus the
  /// stage's own word — because five stage names do not fit across a phone
  /// without breaking mid-word (D10). Everywhere else it is the full strip.
  Widget _strip(
    BuildContext context,
    FloorListRow row, {
    required bool compact,
  }) {
    final status = waitStatus(row.group);
    final current = row.order.stage.index;
    if (!compact) {
      return StageStrip(
        labels: floorStageLabels,
        current: current,
        status: status,
      );
    }
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Segments(done: current, total: floorStageLabels.length, status: status),
        const SizedBox(height: Space.s6),
        Text(
          floorStageLabels[current],
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: e.small.tint(e.muted),
        ),
      ],
    );
  }

  /// How long the item has waited, in mono, in `warn` while it waits on a
  /// person — with the exact time behind it in a tip (D10: the age is never
  /// hover-only, so a touch long press opens it).
  Widget _forLabel(BuildContext context, FloorListRow row) {
    final e = Ember.of(context);
    if (row.forLabel.isEmpty) return const SizedBox.shrink();
    final text = Text(
      row.forLabel,
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: e.monoSmall.tint(
        row.group == FloorWaitGroup.you ? e.warn : e.muted,
      ),
    );
    final since = row.since;
    if (since == null) return text;
    return Tip(
      message: row.group == FloorWaitGroup.merged
          ? 'Merged at ${exactTimeLabel(since)}'
          : 'Waiting since ${exactTimeLabel(since)}',
      child: text,
    );
  }
}

/// The Floor's one health line (D9): whether the factory is running, the lanes
/// in use, how many items' current span is lost and — once a timeline has been
/// read — how much recent time was lost.
///
/// The screen draws it, not the list, so it is present in every state the Floor
/// can be in: an empty floor and a floor whose read failed both still say what
/// the factory is doing. It wraps rather than scrolling sideways at 390 (D10).
class FloorHealthBar extends StatelessWidget {
  const FloorHealthBar({super.key, required this.health, this.onOpenTimeline});

  final FloorHealthLine health;

  /// Opens the Timeline view (D9's link). Null draws the link inert, as a
  /// caller with no Timeline to show does.
  final VoidCallback? onOpenTimeline;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final (status, word) = _scheduler(health);
    final parts = <Widget>[
      Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Dot(status, tooltip: 'Scheduler ${word.toLowerCase()}'),
          const SizedBox(width: Space.s6),
          Text(word, style: e.small.tint(status.color(e))),
        ],
      ),
      if (health.lanes > 0)
        Text(
          'Lanes ${health.lanesBusy} of ${health.lanes}',
          style: e.monoSmall.tint(e.muted),
        ),
      // Capacity with nothing eligible to run on it: the person can see a slot
      // is sitting idle rather than guessing why the floor has not moved (D3).
      if (health.idleSlots > 0)
        Text(
          'Idle slots: ${health.idleSlots}',
          style: e.monoSmall.tint(e.muted),
        ),
      Text(
        'Lost now ${health.lostNow}',
        style: e.monoSmall.tint(health.lostNow > 0 ? e.warn : e.muted),
      ),
      if (health.hasLostRecent)
        Text(
          'Lost in 12h ${_durationLabel(health.lostRecent)}',
          style: e.monoSmall.tint(e.warn),
        ),
      // The way to the Timeline view (D8, D9): the lost time beside it is the
      // sum this view reads, so the link goes where the number came from.
      Btn('Timeline →', onTap: onOpenTimeline),
    ];
    return Wrap(
      spacing: Space.s12,
      runSpacing: Space.s8,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: parts,
    );
  }

  /// The scheduler's dot and its word. A bridge that said nothing about its
  /// scheduler is drawn as unknown, never as a running factory.
  static (Status, String) _scheduler(FloorHealthLine health) =>
      switch (health.scheduler) {
        'running' => (Status.running, 'Running'),
        'waiting' => (Status.ready, 'Waiting'),
        'stopped' => (Status.failed, 'Stopped'),
        'stuck' => (Status.failed, 'Stuck'),
        _ => (Status.idle, 'Unknown'),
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

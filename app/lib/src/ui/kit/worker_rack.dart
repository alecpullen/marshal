import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'cut_text.dart';
import 'dot.dart';
import 'hairline.dart';
import 'label.dart';
import 'press.dart';
import 'segments.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// How far along one thing a worker is — its todos, its plan's tasks — shown
/// as a count in words and, when the count is known, a [Segments] bar.
@immutable
class RackProgressData {
  const RackProgressData({
    required this.label,
    required this.total,
    this.done,
    this.unknownWord = 'unknown',
  });

  /// What is being counted: "Todos", "Plan tasks".
  final String label;

  /// How many there are. Never zero: a thing with nothing to count has no
  /// progress row, rather than "0 of 0".
  final int total;

  /// How many are done, or null when that cannot be read. The row then says
  /// [unknownWord] after the label and draws no bar, because a bar of zero
  /// would claim no progress was made.
  final int? done;

  final String unknownWord;

  /// The row's words: "Todos 3 of 7", or "Plan tasks unknown".
  String get words =>
      done == null ? '$label $unknownWord' : '$label $done of $total';
}

/// One worker slot shown inside [WorkerRack].
@immutable
class RackSlotData {
  const RackSlotData({
    required this.slotCode,
    required this.host,
    required this.role,
    required this.detail,
    required this.status,
    required this.tooltip,
    this.onTap,
    this.summary = '',
    this.age = '',
    this.progress = const [],
    this.route = '',
    this.stateWord = '',
    this.childrenLine,
    this.children = const [],
    this.childrenOpen = false,
    this.onToggleChildren,
    this.lane = false,
    this.laneNumber,
    this.parked = false,
  });

  /// What names the slot: a lane's number ("L2"), which its chip draws.
  final String slotCode;
  final String host;
  final String role;
  final String detail;
  final Status status;
  final String tooltip;
  final VoidCallback? onTap;

  /// One line about what the worker is doing now, or empty when there is
  /// nothing to say. It is cut to one line with an ellipsis; the slot's
  /// tooltip carries it whole.
  final String summary;

  /// How long ago the summary last changed, in the design system's short
  /// words ("8m"), or empty.
  final String age;

  /// How far along the worker is, one row for each thing counted.
  final List<RackProgressData> progress;

  /// The model route the worker answers on, in one mono line (a preset id, or
  /// "model · provider"), or empty when none was reported: the line is left
  /// out, never filled with a guess.
  final String route;

  /// The word the compact layout writes beside the status dot when the
  /// status's own word ([Status.word]) is not the right one: "Free" for an
  /// empty lane. Empty uses the status's word.
  final String stateWord;

  /// The one line the card says about the worker's children — the counts, or
  /// why the bridge is holding its report back — or null when it has none to
  /// speak of. It is the disclosure's label, and the card draws nothing in its
  /// place when it is null.
  final String? childrenLine;

  /// The worker's children, one row each. Drawn only while [childrenOpen], so
  /// a closed card stays the height it always was.
  final List<RackChildData> children;

  /// Whether the child rows are open. Closed by default, and kept open per
  /// worker by whoever holds the card's state — a disclosure is not a modal,
  /// so it survives the rebuilds a live screen makes.
  final bool childrenOpen;

  /// Opens and closes the child rows. Null draws the line as plain text: a
  /// card that cannot disclose says the count and no more.
  final VoidCallback? onToggleChildren;

  /// Whether the slot is a lane of the host's queue — held by an order or free —
  /// rather than a worker. A lane is drawn as a compact chip.
  final bool lane;

  /// The lane this row is, set on a free or held lane and on the worker in one,
  /// so a lane is one row, never a chip and a card.
  final int? laneNumber;

  /// Whether the worker is parked: its runtime stopped and its session saved.
  /// Parked workers are not drawn among the running ones; the rack folds them
  /// into a group of their own, closed until a person opens it.
  final bool parked;
}

/// The tint a child's row takes: running work, a finished child, a failure, and
/// everything else — cancelled, or a status this build does not know.
///
/// It mirrors `RackChildTint` in the model, which the kit does not import. The
/// words are not coloured by it alone: the row spells out the status the agent
/// reported, so colour is never the only carrier (design-system.md §6).
enum RackChildTone {
  running,
  done,
  error,
  muted;

  /// Its colour: `active` while it runs, `ok` when it finished, `err` when it
  /// failed, and `muted` for a cancelled child or a status this build has never
  /// seen — never a colour that claims success.
  Color color(Ember e) => switch (this) {
    RackChildTone.running => e.active,
    RackChildTone.done => e.ok,
    RackChildTone.error => e.err,
    RackChildTone.muted => e.muted,
  };
}

/// One child inside a worker's disclosed list: what the session called it, what
/// it is doing, where it runs and — while it runs — what it last said.
@immutable
class RackChildData {
  const RackChildData({
    required this.label,
    required this.statusWord,
    required this.tone,
    required this.tooltip,
    this.route = '',
    this.headline = '',
    this.integration = '',
    this.onTap,
  });

  /// What the session called it, or "Subagent {id}" when it named none.
  final String label;

  /// What it is doing, in the agent's words. It is always drawn: a row's
  /// status is never its colour alone.
  final String statusWord;

  final RackChildTone tone;

  /// What the row says on hover: what opening it does, or why it cannot be
  /// opened.
  final String tooltip;

  /// Its route in mono, or empty when the agent reported none.
  final String route;

  /// The running child's latest narration in one line, or empty.
  final String headline;

  /// What became of an isolated child's work — "merged", "no changes",
  /// "discarded", "merge conflict" — or empty.
  final String integration;

  /// Opens the child's transcript, or null when the agent keeps no state to
  /// read: the row is then a fact, not a disabled button.
  final VoidCallback? onTap;
}

/// The lanes and workers of one host. [name] is null when there is one host,
/// and then no heading is drawn.
@immutable
class RackGroupData {
  const RackGroupData({
    this.name,
    this.facts = '',
    this.notes = const [],
    this.lost = false,
    required this.slots,
  });

  final String? name;

  /// "4 lanes · 3 held".
  final String facts;

  /// Whether it can be reached, and its capacity, in words.
  final List<String> notes;

  /// Draws the first note in `err`: the host cannot be reached.
  final bool lost;
  final List<RackSlotData> slots;
}

/// The Factory Floor's worker rack (factory-floor.md §5): one summary line
/// that opens into the running workers, the lanes as compact chips and, last, a
/// group of the parked workers that is closed until it is opened.
///
/// The rack is controlled. [onToggle] and [onToggleParked] are the caller's to
/// answer, with [open] and [parkedOpen] the state it keeps, so the choice
/// outlives a rebuild and, where the caller stores it, a reload. A rack with no
/// [onToggle] draws open, with a plain label and no disclosure: nothing is
/// hidden from a caller that cannot reveal it.
class WorkerRack extends StatelessWidget {
  const WorkerRack({
    super.key,
    required this.label,
    required this.groups,
    this.summary = '',
    this.open = true,
    this.onToggle,
    this.parkedOpen = false,
    this.onToggleParked,
    this.hint,
    this.empty = 'No active workers',
    this.pinHeader = false,
  });

  /// For a rack held to a height at the foot of a column: the heading line
  /// stays put and the workers under it scroll in what is left.
  final bool pinHeader;

  final String label;
  final List<RackGroupData> groups;

  /// The one line the rack says about itself after its label: how many lanes
  /// are busy, how many workers run and how many are parked. It is what a
  /// closed rack is.
  final String summary;

  /// Whether the rack shows its workers. Ignored without [onToggle].
  final bool open;

  /// Opens and closes the rack, or null for a rack that is always open.
  final VoidCallback? onToggle;

  /// Whether the parked group shows its rows. Ignored without
  /// [onToggleParked].
  final bool parkedOpen;

  /// Opens and closes the parked group, or null to show its rows always.
  final VoidCallback? onToggleParked;

  /// A line of help shown at the right of the header while the rack is open and
  /// wide enough to spare it.
  final String? hint;
  final String empty;

  @override
  Widget build(BuildContext context) {
    final shown = onToggle == null || open;
    return Surface.flush(
      level: SurfaceLevel.surface,
      bordered: false,
      radius: Radii.bar,
      child: LayoutBuilder(
        builder: (context, constraints) {
          // Below the narrow breakpoint the rack is a list: one full-width
          // row for each lane and worker, whose lines wrap, rather than
          // tiles a quarter of the screen too narrow to say what a worker
          // is doing.
          final compact = constraints.maxWidth < Layout.narrow;
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              const Hairline(),
              Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: Space.s12,
                  vertical: Space.s4,
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    _header(context, compact: compact, shown: shown),
                    if (shown && !pinHeader)
                      ..._body(context, compact: compact),
                  ],
                ),
              ),
              if (shown && pinHeader)
                Flexible(
                  child: SingleChildScrollView(
                    padding: const EdgeInsets.symmetric(horizontal: Space.s12),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      mainAxisSize: MainAxisSize.min,
                      children: _body(context, compact: compact),
                    ),
                  ),
                ),
            ],
          );
        },
      ),
    );
  }

  /// What needs a person's eye, when the rack is closed and cannot show it: the
  /// worst status among the workers that are not parked, or null when none is
  /// worse than running.
  Iterable<RackSlotData> get _allSlots sync* {
    for (final group in groups) {
      yield* group.slots;
    }
  }

  Status? get _attention {
    var found = false;
    for (final slot in _allSlots) {
      if (slot.parked) continue;
      if (slot.laneNumber != null && slot.lane) continue;
      if (slot.status == Status.needsYou) return Status.needsYou;
      if (slot.status == Status.failed) found = true;
    }
    return found ? Status.failed : null;
  }

  Widget _header(
    BuildContext context, {
    required bool compact,
    required bool shown,
  }) {
    final e = Ember.of(context);
    final toggle = onToggle;
    final attention = shown ? null : _attention;
    final line = ConstrainedBox(
      constraints: BoxConstraints(minHeight: compact ? Sizes.touch : Sizes.row),
      child: Row(
        children: [
          if (toggle != null) ...[
            Icon(
              shown ? Glyphs.chevron_down : Glyphs.chevron_right,
              size: Sizes.iconRow,
              color: e.muted,
            ),
            const SizedBox(width: Space.s8),
          ],
          Text(label, style: e.bodyStrong),
          if (attention != null) ...[
            const SizedBox(width: Space.s8),
            Dot(
              attention,
              tooltip: attention == Status.needsYou
                  ? 'A worker needs you'
                  : 'A worker failed',
            ),
          ],
          if (summary.isNotEmpty) ...[
            const SizedBox(width: Space.s8),
            Flexible(
              child: CutText(
                summary,
                maxLines: compact ? 2 : 1,
                style: e.small.tint(e.muted),
              ),
            ),
          ],
          if (shown && !compact && hint != null) ...[
            const SizedBox(width: Space.s12),
            Expanded(
              child: CutText(
                hint!,
                maxLines: 1,
                textAlign: TextAlign.end,
                style: e.monoSmall.tint(e.faint),
              ),
            ),
          ],
        ],
      ),
    );
    if (toggle == null) return line;
    final message = shown ? 'Hide the workers' : 'Show the workers';
    return Tip(
      message: message,
      child: Press(
        onTap: toggle,
        semanticLabel: message,
        builder: (context, state) => DecoratedBox(
          decoration: BoxDecoration(
            color: state.hovered ? e.hover : null,
            borderRadius: BorderRadius.circular(Radii.control),
          ),
          child: line,
        ),
      ),
    );
  }

  List<Widget> _body(BuildContext context, {required bool compact}) {
    final e = Ember.of(context);
    final parked = [
      for (final slot in _allSlots)
        if (slot.parked) slot,
    ];
    final anyLive = _allSlots.any((slot) => !slot.parked && !slot.lane);
    final anyLane = _allSlots.any((slot) => slot.laneNumber != null && !slot.parked);
    final out = <Widget>[
      const SizedBox(height: Space.s4),
      if (!anyLive && !anyLane)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s8),
          child: Text(empty, style: e.small.tint(e.muted)),
        ),
      for (final (index, group) in groups.indexed) ...[
        if (index > 0) const SizedBox(height: Space.s12),
        ..._group(context, group, compact: compact),
      ],
      if (parked.isNotEmpty) ...[
        const SizedBox(height: Space.s8),
        _parkedGroup(context, parked, compact: compact),
      ],
      const SizedBox(height: Space.s4),
    ];
    return out;
  }

  /// One host's lanes and workers, under its heading when there is more than
  /// one host.
  List<Widget> _group(
    BuildContext context,
    RackGroupData group, {
    required bool compact,
  }) {
    final e = Ember.of(context);
    final lanes = [
      for (final slot in group.slots)
        if (!slot.parked && slot.laneNumber != null) slot,
    ]..sort((a, b) => a.laneNumber!.compareTo(b.laneNumber!));
    final live = [
      for (final slot in group.slots)
        if (!slot.parked && slot.laneNumber == null && !slot.lane) slot,
    ];
    final name = group.name;
    return [
      if (name != null) ...[
        Row(
          crossAxisAlignment: CrossAxisAlignment.baseline,
          textBaseline: TextBaseline.alphabetic,
          children: [
            Expanded(
              child: CutText(name, maxLines: 1, style: e.bodyStrong),
            ),
            if (group.facts.isNotEmpty) ...[
              const SizedBox(width: Space.s8),
              Text(group.facts, maxLines: 1, style: e.small.tint(e.muted)),
            ],
          ],
        ),
        for (final (index, note) in group.notes.indexed) ...[
          const SizedBox(height: Space.s2),
          CutText(
            note,
            maxLines: 2,
            style: e.small.tint(index == 0 && group.lost ? e.err : e.muted),
          ),
        ],
        const SizedBox(height: Space.s4),
      ],
      for (final lane in lanes) _laneRow(context, lane, compact: compact),
      if (live.isNotEmpty)
        if (compact)
          Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (i, slot) in live.indexed) ...[
                if (i > 0) const SizedBox(height: Space.s8),
                _WorkerCard(slot, compact: true),
              ],
            ],
          )
        else
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              for (final slot in live) _WorkerCard(slot, compact: false),
            ],
          ),
    ];
  }

  /// A lane as one row: its number, the title in `bodyStrong`, the words in
  /// `small` `muted` and the age. A worker in the lane is that same row with
  /// its progress and children lines under it.
  Widget _laneRow(
    BuildContext context,
    RackSlotData lane, {
    required bool compact,
  }) {
    final e = Ember.of(context);
    final laneNumber = lane.laneNumber!;
    final free = lane.stateWord.isNotEmpty && lane.stateWord == 'Free';
    final title = free ? lane.stateWord : lane.role;
    final age = lane.age;
    final words = lane.detail;
    final row = Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: Space.s24,
          child: Text(
            'L$laneNumber',
            maxLines: 1,
            style: e.monoSmall.tint(e.faint),
          ),
        ),
        const SizedBox(width: Space.s8),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(
                    child: CutText(
                      title,
                      maxLines: compact ? 2 : 1,
                      style: e.bodyStrong,
                    ),
                  ),
                  if (age.isNotEmpty) ...[
                    const SizedBox(width: Space.s8),
                    Text(age, style: e.monoSmall.tint(e.faint)),
                  ],
                ],
              ),
              if (words.isNotEmpty) ...[
                const SizedBox(height: Space.s2),
                CutText(
                  words,
                  maxLines: compact ? 2 : 1,
                  style: e.small.tint(e.muted),
                ),
              ],
              if (lane.summary.isNotEmpty && !free) ...[
                const SizedBox(height: Space.s2),
                CutText(
                  lane.summary,
                  maxLines: compact ? 2 : 1,
                  style: e.small.tint(e.muted),
                ),
              ],
              for (final progress in lane.progress) ...[
                const SizedBox(height: Space.s6),
                CutText(
                  progress.words,
                  maxLines: 1,
                  style: e.monoSmall.tint(e.muted),
                ),
                if (progress.done != null) ...[
                  const SizedBox(height: Space.s2),
                  Segments(
                    done: progress.done!,
                    total: progress.total,
                    status: lane.status,
                  ),
                ],
              ],
              if (lane.childrenLine != null) ...[
                const SizedBox(height: Space.s6),
                _childrenLine(context, lane),
              ],
              if (lane.childrenOpen && lane.children.isNotEmpty) ...[
                const SizedBox(height: Space.s4),
                for (final child in lane.children) _childRow(context, child),
              ],
            ],
          ),
        ),
      ],
    );
    final tappable = Press(
      onTap: lane.onTap,
      semanticLabel: lane.tooltip,
      builder: (context, state) => DecoratedBox(
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: ConstrainedBox(
          constraints: BoxConstraints(
            minHeight: compact ? Sizes.touch : Sizes.row,
          ),
          child: Padding(
            padding: EdgeInsets.symmetric(
              horizontal: Space.s4,
              vertical: compact ? Space.s8 : Space.s4,
            ),
            child: row,
          ),
        ),
      ),
    );
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s4),
      child: Tip(message: lane.tooltip, child: tappable),
    );
  }

  Widget _parkedGroup(
    BuildContext context,
    List<RackSlotData> parked, {
    required bool compact,
  }) {
    final e = Ember.of(context);
    final toggle = onToggleParked;
    final shown = toggle == null || parkedOpen;
    final count = parked.length;
    final noun = count == 1 ? 'parked agent' : 'parked agents';
    final header = ConstrainedBox(
      constraints: BoxConstraints(minHeight: compact ? Sizes.touch : Sizes.row),
      child: Row(
        children: [
          if (toggle != null) ...[
            Icon(
              shown ? Glyphs.chevron_down : Glyphs.chevron_right,
              size: Sizes.iconInline,
              color: e.faint,
            ),
            const SizedBox(width: Space.s8),
          ],
          Text('$count parked', style: e.small.tint(e.muted)),
        ],
      ),
    );
    final message = shown ? 'Hide the $noun' : 'Show the $noun';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (toggle == null)
          header
        else
          Tip(
            message: message,
            child: Press(
              onTap: toggle,
              semanticLabel: message,
              builder: (context, state) => DecoratedBox(
                decoration: BoxDecoration(
                  color: state.hovered ? e.hover : null,
                  borderRadius: BorderRadius.circular(Radii.control),
                ),
                child: header,
              ),
            ),
          ),
        if (shown)
          for (final slot in parked) _ParkedRow(slot, compact: compact),
      ],
    );
  }
}

SurfaceTone _toneOf(Status status) => switch (status) {
  Status.running => SurfaceTone.active,
  Status.needsYou => SurfaceTone.attention,
  Status.failed => SurfaceTone.failing,
  Status.ready => SurfaceTone.ok,
  Status.idle => SurfaceTone.plain,
};

/// A parked worker as one line, so thirty of them stay a short list: its role
/// and the item it waits on, with the status's word only when the item needs a
/// person. It opens what a worker opens.
class _ParkedRow extends StatelessWidget {
  const _ParkedRow(this.slot, {required this.compact});

  final RackSlotData slot;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final attention = slot.status == Status.needsYou;
    final line = Row(
      children: [
        Dot(slot.status, tooltip: slot.tooltip),
        const SizedBox(width: Space.s8),
        Flexible(
          flex: 0,
          child: CutText(slot.role, maxLines: 1, style: e.small.tint(e.fg)),
        ),
        const SizedBox(width: Space.s8),
        Expanded(
          child: CutText(
            slot.detail,
            maxLines: compact ? 2 : 1,
            style: e.small.tint(e.muted),
          ),
        ),
        if (attention) ...[
          const SizedBox(width: Space.s8),
          Text(slot.status.word, style: e.small.tint(e.warn)),
        ],
      ],
    );
    final row = Tip(
      message: slot.tooltip,
      child: Press(
        onTap: slot.onTap,
        semanticLabel: slot.tooltip,
        builder: (context, state) => DecoratedBox(
          decoration: BoxDecoration(
            color: state.hovered ? e.hover : null,
            borderRadius: BorderRadius.circular(Radii.control),
          ),
          child: ConstrainedBox(
            constraints: BoxConstraints(
              minHeight: compact ? Sizes.touch : Sizes.row,
            ),
            child: Padding(
              padding: const EdgeInsets.only(left: Space.s16, right: Space.s4),
              child: line,
            ),
          ),
        ),
      ),
    );
    if (slot.childrenLine == null) return row;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        row,
        Padding(
          padding: const EdgeInsets.only(left: Space.s24),
          child: _childrenLine(context, slot),
        ),
        if (slot.childrenOpen && slot.children.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(left: Space.s24),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                for (final child in slot.children) _childRow(context, child),
              ],
            ),
          ),
      ],
    );
  }
}

/// A running (or otherwise live) worker: what it is, what it is doing, how far
/// along it is and where it runs.
///
/// Wide, it is a card that grows to its content up to `Layout.rackSlotMax`;
/// below `Layout.narrow` it fills the width and its lines wrap.
class _WorkerCard extends StatelessWidget {
  const _WorkerCard(this.slot, {required this.compact});

  final RackSlotData slot;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    // Running is what the dot, the tint and the rack's own count already say;
    // every other state is a word, because colour is never the only carrier.
    final word = slot.status == Status.running
        ? ''
        : slot.stateWord.isEmpty
        ? slot.status.word
        : slot.stateWord;
    final wordColour = slot.status == Status.idle
        ? e.muted
        : slot.status.color(e);
    final where = [
      if (slot.host.isNotEmpty) slot.host,
      if (slot.route.isNotEmpty) slot.route,
    ].join(' · ');
    final body = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Row(
          children: [
            Dot(slot.status, tooltip: slot.tooltip),
            const SizedBox(width: Space.s8),
            Expanded(
              child: CutText(
                slot.role,
                maxLines: compact ? 2 : 1,
                style: e.bodyStrong,
              ),
            ),
            if (word.isNotEmpty) ...[
              const SizedBox(width: Space.s8),
              Text(word, style: e.small.tint(wordColour)),
            ],
            if (slot.age.isNotEmpty) ...[
              const SizedBox(width: Space.s8),
              Text(slot.age, style: e.monoSmall.tint(e.faint)),
            ],
          ],
        ),
        if (slot.detail.isNotEmpty)
          CutText(
            slot.detail,
            maxLines: compact ? 3 : 1,
            style: e.small.tint(e.muted),
          ),
        if (slot.summary.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: Space.s2),
            child: CutText(
              slot.summary,
              maxLines: compact ? 3 : 1,
              style: e.small.tint(e.fg),
            ),
          ),
        for (final row in slot.progress) ...[
          const SizedBox(height: Space.s6),
          CutText(row.words, maxLines: 1, style: e.monoSmall.tint(e.muted)),
          if (row.done != null) ...[
            const SizedBox(height: Space.s2),
            Segments(done: row.done!, total: row.total, status: slot.status),
          ],
        ],
        if (slot.childrenLine != null) ...[
          const SizedBox(height: Space.s6),
          _childrenLine(context, slot),
        ],
        if (slot.childrenOpen && slot.children.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          for (final child in slot.children) _childRow(context, child),
        ],
        if (where.isNotEmpty) ...[
          const SizedBox(height: Space.s6),
          CutText(
            where,
            maxLines: compact ? 2 : 1,
            style: e.monoSmall.tint(e.faint),
          ),
        ],
      ],
    );
    final card = Tip(
      message: slot.tooltip,
      child: Surface(
        level: SurfaceLevel.card,
        tone: _toneOf(slot.status),
        padding: EdgeInsets.all(compact ? Space.s12 : Space.s8),
        onTap: slot.onTap,
        child: compact ? body : IntrinsicWidth(child: body),
      ),
    );
    return compact
        ? card
        : ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: Layout.rackSlotMax),
            child: card,
          );
  }
}

/// The line that says what the worker's children are and, when the caller can
/// open them, discloses the rows. A line with no toggle is plain text: a card
/// that cannot open them still says how many there are.
///
/// Shared by both rack layouts: the tiles and, below `Layout.narrow`, the
/// compact full-width rows, so a worker's children are never a wide-only extra.
Widget _childrenLine(BuildContext context, RackSlotData slot) {
  final open = slot.childrenOpen;
  final toggle = slot.onToggleChildren;
  final message = open ? 'Hide its subagents' : 'Show its subagents';
  final line = Row(
    children: [
      if (toggle != null)
        Icon(
          open ? Glyphs.chevron_down : Glyphs.chevron_right,
          size: Sizes.iconInline,
          color: Ember.of(context).faint,
        ),
      if (toggle != null) const SizedBox(width: Space.s4),
      Flexible(
        child: CutText(
          slot.childrenLine!,
          maxLines: 1,
          style: Ember.of(context).monoSmall.tint(Ember.of(context).muted),
        ),
      ),
    ],
  );
  if (toggle == null) return line;
  return Tip(
    message: message,
    child: Press(
      onTap: toggle,
      semanticLabel: message,
      builder: (context, state) => DecoratedBox(
        decoration: BoxDecoration(
          color: state.hovered ? Ember.of(context).hover : null,
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: Space.s2),
          child: line,
        ),
      ),
    ),
  );
}

/// One child: its label and status above, its model and what it is doing
/// below. A row that can be opened is a button; one that cannot is a fact
/// with a tooltip that says why.
Widget _childRow(BuildContext context, RackChildData child) {
  final e = Ember.of(context);
  final body = Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    mainAxisSize: MainAxisSize.min,
    children: [
      Row(
        children: [
          // The label and the status never truncate: they are how a person
          // finds the child, so the model and headline below give way first.
          Expanded(
            child: Text(child.label, maxLines: 2, style: e.small.tint(e.fg)),
          ),
          const SizedBox(width: Space.s6),
          Text(child.statusWord, style: e.monoSmall.tint(child.tone.color(e))),
          if (child.integration.isNotEmpty) ...[
            const SizedBox(width: Space.s4),
            Text(child.integration, style: e.monoSmall.tint(e.muted)),
          ],
        ],
      ),
      if (child.route.isNotEmpty || child.headline.isNotEmpty)
        Row(
          children: [
            if (child.route.isNotEmpty)
              Flexible(
                child: CutText(
                  child.route,
                  maxLines: 1,
                  style: e.monoSmall.tint(e.faint),
                ),
              ),
            if (child.route.isNotEmpty && child.headline.isNotEmpty)
              const SizedBox(width: Space.s6),
            if (child.headline.isNotEmpty)
              Expanded(
                child: CutText(
                  child.headline,
                  maxLines: 1,
                  textAlign: TextAlign.end,
                  style: e.monoSmall.tint(e.muted),
                ),
              ),
          ],
        ),
    ],
  );
  final row = Padding(
    padding: const EdgeInsets.only(left: Space.s12, top: Space.s2),
    child: body,
  );
  final tipped = Tip(
    message: child.tooltip,
    child: Press(
      onTap: child.onTap,
      semanticLabel: child.tooltip,
      builder: (context, state) => DecoratedBox(
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: row,
      ),
    ),
  );
  if (child.onTap != null) return tipped;
  // A row that cannot be opened still belongs to the row, not to the card's
  // own tap: a tap on it opens nothing, rather than the worker's transcript
  // the row is not about.
  return GestureDetector(
    behavior: HitTestBehavior.opaque,
    onTap: () {},
    child: tipped,
  );
}

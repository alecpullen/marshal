import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'hairline.dart';
import 'label.dart';
import 'running_bar.dart';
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
  });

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
}

/// Bottom live worker rack strip (factory-floor.md §5).
class WorkerRack extends StatelessWidget {
  const WorkerRack({
    super.key,
    required this.label,
    required this.slots,
    this.hint,
    this.empty = 'No active workers',
  });

  final String label;
  final List<RackSlotData> slots;
  final String? hint;
  final String empty;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Surface.flush(
      level: SurfaceLevel.surface,
      bordered: false,
      radius: Radii.bar,
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: Layout.rackHeight),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            const Hairline(),
            Padding(
              padding: const EdgeInsets.symmetric(
                horizontal: Space.s12,
                vertical: Space.s8,
              ),
              child: LayoutBuilder(
                builder: (context, constraints) {
                  final showHint = constraints.maxWidth >= Layout.narrow;
                  return Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Row(
                        children: [
                          Expanded(child: Label(label)),
                          if (showHint && hint != null) ...[
                            const SizedBox(width: Space.s12),
                            Flexible(
                              child: Text(
                                hint!,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                textAlign: TextAlign.end,
                                style: e.monoSmall.tint(e.faint),
                              ),
                            ),
                          ],
                        ],
                      ),
                      const SizedBox(height: Space.s8),
                      if (slots.isEmpty)
                        Text(empty, style: e.small.tint(e.muted))
                      else
                        Wrap(
                          spacing: Space.s8,
                          runSpacing: Space.s8,
                          children: [
                            for (final slot in slots) _RackSlotCard(slot),
                          ],
                        ),
                    ],
                  );
                },
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _RackSlotCard extends StatelessWidget {
  const _RackSlotCard(this.slot);

  final RackSlotData slot;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final tone = switch (slot.status) {
      Status.running => SurfaceTone.active,
      Status.needsYou => SurfaceTone.attention,
      Status.failed => SurfaceTone.failing,
      Status.ready => SurfaceTone.ok,
      Status.idle => SurfaceTone.plain,
    };
    return ConstrainedBox(
      constraints: const BoxConstraints(maxWidth: Layout.rackSlotMax),
      child: Tip(
        message: slot.tooltip,
        child: Surface(
          level: SurfaceLevel.card,
          tone: tone,
          padding: const EdgeInsets.all(Space.s8),
          onTap: slot.onTap,
          child: IntrinsicWidth(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Flexible(
                      child: Text(
                        '${slot.slotCode} · ${slot.host}',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.monoSmall.tint(e.muted),
                      ),
                    ),
                    const SizedBox(width: Space.s8),
                    Dot(slot.status, tooltip: slot.tooltip),
                  ],
                ),
                const SizedBox(height: Space.s2),
                Text(
                  slot.role,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.bodyStrong,
                ),
                Text(
                  slot.detail,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.monoSmall.tint(e.muted),
                ),
                if (slot.route.isNotEmpty)
                  Text(
                    slot.route,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.monoSmall.tint(e.faint),
                  ),
                if (slot.summary.isNotEmpty || slot.age.isNotEmpty)
                  Row(
                    children: [
                      Expanded(
                        child: Text(
                          slot.summary,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: e.small.tint(e.fg),
                        ),
                      ),
                      if (slot.age.isNotEmpty) ...[
                        const SizedBox(width: Space.s8),
                        Text(slot.age, style: e.monoSmall.tint(e.faint)),
                      ],
                    ],
                  ),
                for (final row in slot.progress) ...[
                  const SizedBox(height: Space.s6),
                  Text(
                    row.words,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.monoSmall.tint(e.muted),
                  ),
                  if (row.done != null) ...[
                    const SizedBox(height: Space.s2),
                    Segments(
                      done: row.done!,
                      total: row.total,
                      status: slot.status,
                    ),
                  ],
                ],
                if (slot.status == Status.running) ...[
                  const SizedBox(height: Space.s6),
                  RunningBar(tooltip: '${slot.role} running'),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}

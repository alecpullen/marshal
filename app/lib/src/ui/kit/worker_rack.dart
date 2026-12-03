import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'hairline.dart';
import 'label.dart';
import 'running_bar.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One live worker slot shown inside [WorkerRack].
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
  });

  final String slotCode;
  final String host;
  final String role;
  final String detail;
  final Status status;
  final String tooltip;
  final VoidCallback? onTap;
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
    return Tip(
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
              if (slot.status == Status.running) ...[
                const SizedBox(height: Space.s6),
                RunningBar(tooltip: '${slot.role} running'),
              ],
            ],
          ),
        ),
      ),
    );
  }
}

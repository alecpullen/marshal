import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'press.dart';
import 'vocabulary.dart';

/// One worker of a work item in a list (design-system.md §5): its status dot,
/// its name, one line on what it did or waits for, and its time. With [onTap]
/// it opens the worker's transcript and ends in a chevron. It draws no border
/// of its own; the list puts a `Hairline` between lines.
class WorkerLine extends StatelessWidget {
  const WorkerLine({
    super.key,
    required this.name,
    required this.line,
    required this.status,
    this.statusWord,
    this.time,
    this.onTap,
  });

  final String name;
  final String line;
  final Status status;

  /// The dot's tooltip, where the status word is not enough.
  final String? statusWord;

  /// How long it worked, already in words. Null draws none.
  final String? time;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Press(
      onTap: onTap,
      ringInside: true,
      builder: (context, state) => Container(
        color: state.hovered ? e.hover : null,
        constraints: const BoxConstraints(minHeight: Sizes.touch),
        padding: const EdgeInsets.symmetric(vertical: Space.s8),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            SizedBox(
              width: Space.s16,
              height: Space.s20,
              child: Center(child: Dot(status, tooltip: statusWord)),
            ),
            const SizedBox(width: Space.s8),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(name, style: e.bodyStrong),
                  if (line.isNotEmpty) Text(line, style: e.small.tint(e.muted)),
                ],
              ),
            ),
            if (time case final time?) ...[
              const SizedBox(width: Space.s8),
              SizedBox(
                height: Space.s20,
                child: Center(
                  child: Text(time, style: e.monoSmall.tint(e.muted)),
                ),
              ),
            ],
            if (onTap != null) ...[
              const SizedBox(width: Space.s8),
              SizedBox(
                height: Space.s20,
                child: Icon(
                  Glyphs.chevron_right,
                  size: Sizes.iconInline,
                  color: e.faint,
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

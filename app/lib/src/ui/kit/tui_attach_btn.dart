import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// Standardized handoff button to attach to an agent session in the terminal
/// (`marshal attach ...`). Always carries a [Tip] naming the exact [command].
class TuiAttachBtn extends StatelessWidget {
  const TuiAttachBtn({
    super.key,
    required this.command,
    required this.onTap,
    this.label = 'Open in TUI',
    this.compact = false,
  });

  final String command;
  final VoidCallback onTap;
  final String label;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final text = compact ? 'TUI' : label;
    return Tip(
      message: 'Copy and attach in terminal: $command',
      child: Press(
        onTap: onTap,
        radius: Radii.control,
        semanticLabel: '$label: $command',
        builder: (context, state) {
          Widget body = ConstrainedBox(
            constraints: const BoxConstraints(minHeight: Sizes.control),
            child: Surface(
              level: SurfaceLevel.card,
              tone: SurfaceTone.plain,
              radius: Radii.control,
              padding: const EdgeInsets.symmetric(
                horizontal: Space.s8,
                vertical: Space.s4,
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(
                    Glyphs.chevron_right,
                    size: Sizes.iconInline,
                    color: e.accent,
                  ),
                  const SizedBox(width: Space.s4),
                  Flexible(
                    child: Text(
                      text,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.monoSmall.tint(e.accent),
                    ),
                  ),
                ],
              ),
            ),
          );
          if (state.hovered) {
            body = DecoratedBox(
              position: DecorationPosition.foreground,
              decoration: BoxDecoration(
                color: e.hover,
                borderRadius: BorderRadius.circular(Radii.control),
              ),
              child: body,
            );
          }
          return body;
        },
      ),
    );
  }
}

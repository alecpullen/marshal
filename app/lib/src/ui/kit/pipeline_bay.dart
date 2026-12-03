import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'surface.dart';

/// One numbered assembly-line station column (factory-floor.md §5).
class PipelineBay extends StatelessWidget {
  const PipelineBay({
    super.key,
    required this.ordinal,
    required this.label,
    required this.count,
    required this.children,
    this.empty = 'Nothing in this station',
  });

  final String ordinal;
  final String label;
  final int count;
  final List<Widget> children;
  final String empty;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Surface(
      level: SurfaceLevel.surface,
      padding: const EdgeInsets.all(Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            children: [
              Text(ordinal, style: e.monoSmall.tint(e.accent)),
              const SizedBox(width: Space.s6),
              Expanded(
                child: Text(
                  label.toUpperCase(),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.label.tint(e.muted),
                ),
              ),
              const SizedBox(width: Space.s6),
              Text('$count', style: e.monoSmall.tint(e.faint)),
            ],
          ),
          const SizedBox(height: Space.s8),
          if (children.isEmpty)
            Text(empty, style: e.small.tint(e.faint))
          else
            Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                for (var i = 0; i < children.length; i++) ...[
                  if (i > 0) const SizedBox(height: Space.s8),
                  children[i],
                ],
              ],
            ),
        ],
      ),
    );
  }
}

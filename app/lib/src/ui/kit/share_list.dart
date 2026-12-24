import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'hairline.dart';

/// One part of a whole in a [ShareList].
@immutable
class Share {
  const Share({
    required this.name,
    required this.value,
    required this.fraction,
  });

  final String name;
  final String value;

  /// Its size against the largest part, from 0 to 1.
  final double fraction;
}

/// Where a total went (design-system.md §5): a name, a bar against the largest
/// and the amount in mono. On a narrow list the bar sits under the name.
class ShareList extends StatelessWidget {
  const ShareList(this.shares, {super.key});

  final List<Share> shares;

  @override
  Widget build(BuildContext context) => Box.flush(
    child: LayoutBuilder(
      builder: (context, constraints) {
        final stacked = constraints.maxWidth < Layout.pageList / 2 + Space.s32;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (i, share) in shares.indexed) ...[
              if (i > 0) const Hairline(),
              _row(context, share, stacked),
            ],
          ],
        );
      },
    ),
  );

  Widget _row(BuildContext context, Share share, bool stacked) {
    final e = Ember.of(context);
    final name = Text(
      share.name,
      maxLines: stacked ? 2 : 1,
      overflow: TextOverflow.ellipsis,
      style: e.bodyStrong,
    );
    final value = Text(share.value, style: e.mono.tint(e.muted));
    final bar = ClipRRect(
      borderRadius: BorderRadius.circular(Radii.bar),
      child: SizedBox(
        height: Space.s4,
        child: Stack(
          children: [
            Positioned.fill(child: ColoredBox(color: e.border)),
            FractionallySizedBox(
              widthFactor: share.fraction.clamp(0.0, 1.0),
              heightFactor: 1,
              child: ColoredBox(color: e.muted),
            ),
          ],
        ),
      ),
    );
    return Semantics(
      label: '${share.name}, ${share.value}',
      excludeSemantics: true,
      child: Padding(
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s16,
          vertical: Space.s12,
        ),
        child: stacked
            ? Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      Expanded(child: name),
                      const SizedBox(width: Space.s8),
                      value,
                    ],
                  ),
                  const SizedBox(height: Space.s8),
                  bar,
                ],
              )
            : Row(
                children: [
                  Expanded(child: name),
                  const SizedBox(width: Space.s16),
                  Expanded(child: bar),
                  SizedBox(
                    width: MediaQuery.textScalerOf(context)
                        .scale(Space.s32 * 3),
                    child: Align(
                      alignment: Alignment.centerRight,
                      child: value,
                    ),
                  ),
                ],
              ),
      ),
    );
  }
}

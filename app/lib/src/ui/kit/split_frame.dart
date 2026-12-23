import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'hairline.dart';
import 'surface.dart';

/// A list column beside the page of the row it has open (design-system.md §5,
/// studio-work-layout W1): the list is [Layout.workList] wide and keeps its
/// own scroll; the page takes the rest. Work and Conversations are drawn
/// with it.
class SplitFrame extends StatelessWidget {
  const SplitFrame({super.key, required this.list, required this.page});

  final Widget list;
  final Widget page;

  /// Whether [width] of content has room for the list and a page beside it: a
  /// window at [Layout.medium] or wider, less the navigation's rail.
  static bool fits(double width) =>
      width >= Layout.medium - Layout.rail - Sizes.border;

  @override
  Widget build(BuildContext context) => Surface.flush(
    level: SurfaceLevel.bg,
    bordered: false,
    radius: Radii.bar,
    child: Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SizedBox(width: Layout.workList, child: list),
        const Hairline.vertical(),
        Expanded(
          // The page answers to the room it has, not the window's, and never
          // takes itself for a phone's.
          child: LayoutBuilder(
            builder: (context, box) {
              final media = MediaQuery.of(context);
              return MediaQuery(
                data: media.copyWith(
                  size: Size(
                    box.maxWidth < Layout.narrow ? Layout.narrow : box.maxWidth,
                    media.size.height,
                  ),
                ),
                child: page,
              );
            },
          ),
        ),
      ],
    ),
  );
}

/// The head of a list column: its name, how many it holds, and its controls.
class ListHeader extends StatelessWidget {
  const ListHeader({
    super.key,
    this.title,
    this.leading,
    this.count,
    this.actions = const [],
  }) : assert((title == null) != (leading == null), 'a name or a control');

  /// The list's name. A list under the shell's bar, which names the page, has
  /// a [leading] control or label in its place.
  final String? title;
  final Widget? leading;
  final int? count;
  final List<Widget> actions;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s16,
        Space.s12,
        Space.s12,
        Space.s8,
      ),
      child: Row(
        children: [
          if (leading case final leading?)
            Expanded(
              child: Align(alignment: Alignment.centerLeft, child: leading),
            )
          else
            Expanded(
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.baseline,
                textBaseline: TextBaseline.alphabetic,
                children: [
                  Flexible(
                    child: Text(
                      title!,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.title,
                    ),
                  ),
                  if (count != null) ...[
                    const SizedBox(width: Space.s8),
                    Text('$count', style: e.monoSmall.tint(e.muted)),
                  ],
                ],
              ),
            ),
          for (final action in actions) ...[
            const SizedBox(width: Space.s4),
            action,
          ],
        ],
      ),
    );
  }
}

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';

/// One choice of a few, side by side in one outline (design-system.md §5): the
/// window of a chart, or what a list is grouped by. The chosen one is filled
/// with `selected` and named to assistive technology as selected.
class Segmented extends StatelessWidget {
  const Segmented({
    super.key,
    required this.labels,
    required this.index,
    required this.onChanged,
  });

  final List<String> labels;
  final int index;
  final ValueChanged<int> onChanged;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    return DecoratedBox(
      position: DecorationPosition.foreground,
      decoration: BoxDecoration(
        border: Border.all(color: e.border, width: Sizes.border),
        borderRadius: BorderRadius.circular(Radii.control),
      ),
      child: ClipRRect(
        borderRadius: BorderRadius.circular(Radii.control),
        child: Wrap(
          children: [
            for (final (i, label) in labels.indexed)
              Semantics(
                selected: i == index,
                child: Press(
                  onTap: () => onChanged(i),
                  ringInside: true,
                  builder: (context, state) => Container(
                    color: i == index
                        ? e.selected
                        : (state.hovered ? e.hover : null),
                    constraints: narrow
                        ? const BoxConstraints(minWidth: Sizes.touch)
                        : null,
                    height: narrow ? Sizes.touch : Sizes.control,
                    padding: const EdgeInsets.symmetric(horizontal: Space.s12),
                    child: Center(
                      widthFactor: 1,
                      child: Text(
                        label,
                        style: e.small.tint(i == index ? e.fg : e.muted),
                      ),
                    ),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

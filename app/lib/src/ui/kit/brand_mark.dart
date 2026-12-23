import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// Marshal's mark: the small dark square at the head of the navigation
/// (design-system.md §5, Navigation).
class BrandMark extends StatelessWidget {
  const BrandMark({super.key});

  @override
  Widget build(BuildContext context) => SizedBox.square(
    dimension: Space.s20,
    child: DecoratedBox(
      decoration: BoxDecoration(
        color: Ember.of(context).fg,
        borderRadius: BorderRadius.circular(Radii.control),
      ),
    ),
  );
}

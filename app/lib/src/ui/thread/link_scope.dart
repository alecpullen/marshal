import 'package:flutter/widgets.dart';

import '../../model/factory_store.dart';
import '../../model/place.dart';
import '../scope/studio_scope.dart';

/// What the transcripts beneath it need to follow a reference in an answer:
/// how to open a place, and where work items are read from.
///
/// The shell provides it around the place on screen. A sheet is drawn above the
/// shell, so whoever opens one carries it in with [carry].
class LinkScope extends InheritedWidget {
  const LinkScope({
    super.key,
    required this.open,
    this.factory,
    required super.child,
  });

  /// Opens a place.
  final void Function(Place place) open;

  /// Where items are read from, when the Studio's own scope is not above.
  final FactoryStore? factory;

  static LinkScope? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<LinkScope>();

  /// [child], drawn in the sheet [sheet], with the scope [from] has: following
  /// a reference there closes the sheet first. [child] alone when [from] has
  /// none.
  static Widget carry(
    BuildContext from,
    BuildContext sheet, {
    required Widget child,
  }) {
    final outer = from.getInheritedWidgetOfExactType<LinkScope>();
    if (outer == null) return child;
    return LinkScope(
      open: (place) {
        Navigator.of(sheet).maybePop();
        outer.open(place);
      },
      // The Studio's own scope is not above a sheet either.
      factory:
          outer.factory ??
          from
              .getInheritedWidgetOfExactType<StudioScope>()
              ?.services
              .factory
              .factory,
      child: child,
    );
  }

  @override
  bool updateShouldNotify(LinkScope old) => old.factory != factory;
}

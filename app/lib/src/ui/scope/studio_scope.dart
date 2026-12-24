import '../../model/talk_desk.dart';

import 'package:flutter/widgets.dart';

import 'services.dart';

/// Everything a place needs from outside the UI, built once in main.dart and
/// with fakes in tests (architecture.md §1).
class StudioServices {
  const StudioServices({
    required this.fleet,
    required this.factory,
    required this.attention,
    required this.compose,
    required this.marshal,
    required this.places,
    required this.preferences,
    this.talks,
  });

  /// The threads with Marshal, or null in a build that wires none: the Marshal
  /// page is then Factory watch alone.
  final TalkDesk? talks;

  final FleetServices fleet;
  final FactoryServices factory;
  final AttentionServices attention;
  final ComposeServices compose;
  final MarshalServices marshal;
  final PlaceServices places;
  final Preferences preferences;
}

/// Makes [StudioServices] reachable to every place without threading them
/// through constructors.
class StudioScope extends InheritedWidget {
  const StudioScope({super.key, required this.services, required super.child});

  final StudioServices services;

  static StudioServices? maybeOf(BuildContext context) =>
      context.getInheritedWidgetOfExactType<StudioScope>()?.services;

  static StudioServices of(BuildContext context) {
    final scope = context.dependOnInheritedWidgetOfExactType<StudioScope>();
    assert(scope != null, 'No StudioScope above this widget');
    return scope!.services;
  }

  @override
  bool updateShouldNotify(StudioScope old) => old.services != services;
}

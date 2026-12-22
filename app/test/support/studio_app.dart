import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/route_translation.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/routing/router.dart';
import 'package:marshal_app/src/ui/scope/studio_scope.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

/// The Studio under the router the app runs it on, as `main.dart` builds it
/// (architecture.md §3): a screen pumped directly has no address to write and
/// no history the router keeps.
Widget studioRouted({
  required StudioServices services,
  required Place initialPlace,
  StartPlace? startPage,
  Brightness? brightness,
}) => EmberApp.router(
  brightness: brightness ?? Brightness.light,
  routerConfig: studioRouter(
    initial: startPage?.place ?? initialPlace,
    buildPlace: (context, place) => Studio(
      services: services,
      initialPlace: place,
      startPage: startPage,
      routed: true,
    ),
  ),
);

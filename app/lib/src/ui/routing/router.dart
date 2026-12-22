import 'package:flutter/widgets.dart';
import 'package:go_router/go_router.dart';

import '../../model/place.dart';
import 'redirects.dart';
import 'routes.dart';

/// The Studio's router: one catch-all route, so every place keeps the path it
/// has today (architecture.md §3.1). The fine-grained tree comes in R2.
GoRouter studioRouter({
  required Place initial,
  required Widget Function(BuildContext context, Place place) buildPlace,
}) => GoRouter(
  initialLocation: locationOf(initial),
  redirect: (context, state) => legacyRedirect(state.uri),
  routes: [
    // Now's selection: `/now/<host>/<id>` opens the same place with that row
    // selected (Studio redesign D8, D10).
    GoRoute(
      path: '/now',
      builder: (context, state) => buildPlace(context, placeOf(state.uri)),
      routes: [
        GoRoute(
          path: ':host/:id',
          builder: (context, state) => buildPlace(context, placeOf(state.uri)),
        ),
      ],
    ),
    // Work's selection: `/work/<host>/<id>` is the same place with that item
    // selected (Studio redesign D14).
    GoRoute(
      path: '/work',
      builder: (context, state) => buildPlace(context, placeOf(state.uri)),
      routes: [
        GoRoute(
          path: ':host/:id',
          builder: (context, state) => buildPlace(context, placeOf(state.uri)),
        ),
      ],
    ),
    GoRoute(
      path: '/:rest(.*)',
      builder: (context, state) => buildPlace(context, placeOf(state.uri)),
    ),
  ],
);

/// Opens [location] on the Studio's router, pushing a history entry unless
/// [replace] asks to replace the current one. A screen outside a router — a
/// test that pumps the Studio directly — writes nothing (architecture.md §3).
void openLocation(
  BuildContext context,
  String location, {
  bool replace = false,
}) {
  final router = GoRouter.maybeOf(context);
  if (router == null) return;
  if (replace) {
    // go_router replaces the top page match; telling the framework the report
    // replaces the browser history entry as well (architecture.md §7).
    Router.neglect(context, () => router.replace(location));
  } else {
    router.go(location);
  }
}

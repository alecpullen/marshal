import 'package:flutter/widgets.dart';
import 'package:go_router/go_router.dart';

import '../../model/place.dart';
import 'redirects.dart';
import 'routes.dart';

/// The Studio's router: one catch-all route, so every place keeps the path it
/// has today (architecture.md §3.1).
GoRouter studioRouter({
  required Place initial,
  required Widget Function(BuildContext context, Place place) buildPlace,
}) => GoRouter(
  initialLocation: locationOf(initial),
  redirect: (context, state) => legacyRedirect(state.uri),
  // One page for every place: the shell stays where it is, and the place's
  // own content slides in it (`PlaceSlide`). A route that built a page of its
  // own slid the whole shell, the sidebar with it, and a selection under
  // `/now/<host>/<id>` pushed a second page on `/now`.
  routes: [
    for (final path in const [
      '/now',
      '/now/:host/:id',
      '/work',
      '/work/:host/:id',
      '/:rest(.*)',
    ])
      GoRoute(
        path: path,
        pageBuilder: (context, state) => NoTransitionPage<void>(
          key: const ValueKey<String>('studio'),
          child: buildPlace(context, placeOf(state.uri)),
        ),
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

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
    GoRoute(
      path: '/:rest(.*)',
      builder: (context, state) => buildPlace(context, placeOf(state.uri)),
    ),
  ],
);

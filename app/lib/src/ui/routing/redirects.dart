/// The legacy links the router redirects to their new place, or null when the
/// link needs no redirect (Studio redesign D4).
///
/// `/` is the start page and is Now. `/overview` redirects to `/now`.
/// `/inbox` and `/inbox/<rest>` redirect to `/now?show=needs`, so an old
/// *Needs you* link opens Needs you expanded. `/floor` stays as it is until the
/// Floor is retired (R4).
String? legacyRedirect(Uri uri) {
  final path = uri.path;
  if (path.isEmpty || path == '/') return '/now';
  if (path == '/overview' || path == '/overview/') return '/now';
  if (path == '/inbox' || path == '/inbox/') return '/now?show=needs';
  if (path.startsWith('/inbox/')) return '/now?show=needs';
  return null;
}

import '../../model/place.dart';

/// The legacy links the router redirects to their new place, or null when the
/// link needs no redirect (Studio redesign D4, D14).
///
/// `/` is the start page and is Now. `/overview` redirects to `/now`.
/// `/inbox` and `/inbox/<rest>` redirect to `/now?show=needs`, so an old
/// *Needs you* link opens Needs you expanded. `/floor` is Work: `/floor` goes
/// to `/work`, `/floor/<host>/<id>` to `/work/<host>/<id>`, and an old
/// `/floor?item=<host>/<id>` to the same item's path, so a bookmark, a
/// notification or a shared link keeps its host, its item and its view.
///
/// `/chats` and `/conversation/…`, the Agents place's old links, go to
/// `/agents/…` with their host, project and query.
String? legacyRedirect(Uri uri) {
  final path = uri.path;
  if (path.isEmpty || path == '/') return '/now';
  if (path == '/overview' || path == '/overview/') return '/now';
  if (path == '/inbox' || path == '/inbox/') return '/now?show=needs';
  if (path.startsWith('/inbox/')) return '/now?show=needs';
  if (path == '/floor' || path.startsWith('/floor/')) {
    final rest = path.substring('/floor'.length);
    final query = uri.hasQuery ? '?${uri.query}' : '';
    // Parsing and formatting once is what carries the `item` of an old link
    // into the path, and keeps `view` and every other key the link had.
    final place = parsePlace('/floor$rest$query');
    return formatPlace(place);
  }
  for (final old in const [legacyChatsSegment, legacyConversationSegment]) {
    if (path != '/$old' && !path.startsWith('/$old/')) continue;
    final query = uri.hasQuery ? '?${uri.query}' : '';
    return formatPlace(parsePlace('$path$query'));
  }
  return null;
}

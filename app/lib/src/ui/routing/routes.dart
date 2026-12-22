import '../../model/place.dart';
import '../../model/route_translation.dart';

/// The location a place is written at: the path [formatPlace] prints.
String locationOf(Place place) => formatPlace(place);

/// The place a URI names.
///
/// A Studio path is the URL path; a fragment is ignored, as it always was.
/// A legacy Svelte hash route (`#runs/<id>`, `#chat/<id>`, …) still lands on
/// the place it named (architecture.md A4).
Place placeOf(Uri uri) {
  if (uri.fragment.isNotEmpty && (uri.path.isEmpty || uri.path == '/')) {
    final legacy = translateLegacyHash('#${uri.fragment}');
    if (legacy != null) return legacy;
  }
  final query = uri.hasQuery ? '?${uri.query}' : '';
  final fragment = uri.fragment.isEmpty ? '' : '#${uri.fragment}';
  return parsePlace('${uri.path}$query$fragment');
}

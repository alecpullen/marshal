import '../client/contract.g.dart';
import 'factory_store.dart';
import 'place.dart';

/// How prose names work: the one rule for Marshal's conversation and every
/// transcript (studio-transcripts T15).

/// A code span or a whole link, which are left alone, or a bare number.
final _bareNumber = RegExp(
  r'`[^`]*`|\[[^\]]*\]\([^)]*\)|(?<![\w/&#])#(\d{1,7})\b',
);

final _pullLink = RegExp(r'(?:^#|/pulls?/)(\d{1,7})/?$');

/// [text] with each bare `#689` that [known] answers for made a link.
String markPullNumbers(String text, bool Function(int number) known) {
  if (!text.contains('#')) return text;
  return text.replaceAllMapped(_bareNumber, (match) {
    final whole = match.group(0)!;
    final number = match.group(1);
    if (number == null || !known(int.parse(number))) return whole;
    return '[$whole]($whole)';
  });
}

/// The item on [host] whose pull request [number] is, or null when no item has
/// it or two do: a number two repositories share names neither. [project]
/// keeps the search to one project's items; null searches the whole host.
String? itemOfPull(
  FactoryStore factory,
  String host,
  int number, {
  String? project,
}) {
  String? found;
  for (final FactoryItem item in factory.items(host: host)) {
    if (project != null && item.projectRoot != project) continue;
    if (!item.pRs.any((pr) => pr.number == number)) continue;
    if (found != null) return null;
    found = item.id;
  }
  return found;
}

/// The place [href] opens — a pull request's item, or one of the Studio's own
/// addresses — or null when it names none this Studio can open.
Place? placeOfReference(
  String href, {
  required String host,
  required String? Function(int number) itemOf,
}) {
  final number = _pullLink.firstMatch(href)?.group(1);
  if (number != null) {
    final item = itemOf(int.parse(number));
    return item == null ? null : Place.floorWithItem(host, item);
  }
  if (!href.startsWith('/') || href.startsWith('//')) return null;
  final place = parsePlace(href);
  // parsePlace answers its default for a path it does not know.
  if (place == parsePlace('/no/such/place/here') && href != '/floor') {
    return null;
  }
  return place;
}

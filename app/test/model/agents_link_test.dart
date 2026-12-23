import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/routing/redirects.dart';

/// The Agents place's links (Marshal threads T1): what is written is
/// `/agents/…`, and every `/conversation/…` or `/chats` link written before
/// opens the same page and is redirected.
void main() {
  const root = '/home/u/alpha';
  const encoded = '%2Fhome%2Fu%2Falpha';

  test('every Agents link is written and read back', () {
    for (final (place, link) in <(Place, String)>[
      (const Place(PlaceKind.chats), '/agents'),
      (const Place.conversation(), '/agents/new'),
      (const Place.conversation(id: root), '/agents/$encoded'),
      (
        const Place.conversation(host: 'strix', id: root),
        '/agents/strix/$encoded',
      ),
      (
        const Place.conversation(id: root).withQuery(const {'w': '400'}),
        '/agents/$encoded?w=400',
      ),
    ]) {
      expect(formatPlace(place), link);
      expect(parsePlace(link), place, reason: link);
      expect(legacyRedirect(Uri.parse(link)), isNull, reason: link);
    }
  });

  test('an old link opens the same place and is redirected', () {
    for (final (old, written, place) in <(String, String, Place)>[
      ('/chats', '/agents', const Place(PlaceKind.chats)),
      ('/conversation', '/agents/new', const Place.conversation()),
      (
        '/conversation/$encoded',
        '/agents/$encoded',
        const Place.conversation(id: root),
      ),
      (
        '/conversation/strix/$encoded',
        '/agents/strix/$encoded',
        const Place.conversation(host: 'strix', id: root),
      ),
      (
        '/conversation/$encoded?w=400&t=inspect',
        '/agents/$encoded?t=inspect&w=400',
        const Place.conversation(id: root)
            .withQuery(const {'w': '400', 't': 'inspect'}),
      ),
      (
        '/conversation/strix/$encoded?w=400',
        '/agents/strix/$encoded?w=400',
        const Place.conversation(
          host: 'strix',
          id: root,
        ).withQuery(const {'w': '400'}),
      ),
    ]) {
      expect(parsePlace(old), place, reason: old);
      expect(legacyRedirect(Uri.parse(old)), written, reason: old);
      expect(parsePlace(written), place, reason: written);
    }
  });

  test('the External agents section keeps its link', () {
    const place = Place(PlaceKind.settings, section: 'agents');
    expect(formatPlace(place), '/settings/agents');
    expect(parsePlace('/settings/agents'), place);
  });
}

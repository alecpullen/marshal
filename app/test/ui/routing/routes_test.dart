import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/routing/routes.dart';

/// Every path `parsePlace` accepts today keeps landing on the place it named
/// (architecture.md A4): `locationOf` and `placeOf` are one inverse pair.
void main() {
  final everyPlace = [
    Place.floor(),
    Place.overview(),
    Place(PlaceKind.inbox),
    Place(PlaceKind.pulls),
    Place(PlaceKind.automations),
    Place(PlaceKind.automations, section: 'schedules'),
    Place(PlaceKind.library),
    Place(PlaceKind.library, section: 'memory'),
    Place(PlaceKind.settings),
    Place(PlaceKind.settings, section: 'general'),
    Place(PlaceKind.project, id: '/home/u/alpha'),
    Place(PlaceKind.project, host: 'local', id: '/home/u/alpha'),
    Place.conversation(),
    Place.conversation(id: '/home/u/alpha'),
    Place.conversation(host: 'local', id: '/home/u/alpha'),
    Place(PlaceKind.thread, host: 'local', id: 'a-1'),
    Place(PlaceKind.thread, id: 'a-1'),
    Place.run(id: 'a-1'),
    Place.run(host: 'local', id: 'a-1'),
    Place.marshal(),
    Place.marshal(host: 'strix'),
    Place.marshal(id: 'a-1'),
    Place.marshal(host: 'local', id: 'a-1'),
    Place.marshalDraft('d-1'),
    Place.marshalDraft('d-1', host: 'strix'),
    Place.floorWithItem('local', 'wo-1'),
    Place.floorWithItem('strix', 'wo-1'),
  ];

  test('every place round trips through its location', () {
    for (final place in everyPlace) {
      expect(
        placeOf(Uri.parse(locationOf(place))),
        place,
        reason: locationOf(place),
      );
    }
  });

  test('a project root that needs encoding round trips', () {
    const roots = [
      '/home/u/alpha beta',
      '/home/u/alpha#beta',
      '/home/u/alpha:beta',
      '/home/u/alpha+beta',
      '/home/u/ünïcode',
      '/home/u/alpha/',
      '/',
    ];
    for (final root in roots) {
      final place = Place(PlaceKind.project, id: root);
      expect(placeOf(Uri.parse(locationOf(place))), place, reason: root);
    }
  });

  test('the paths are the ones the design names', () {
    expect(locationOf(const Place.floor()), '/floor');
    expect(locationOf(const Place.overview()), '/overview');
    expect(locationOf(const Place(PlaceKind.inbox)), '/inbox');
    expect(locationOf(const Place(PlaceKind.pulls)), '/pulls');
    expect(locationOf(const Place(PlaceKind.automations)), '/automations');
    expect(locationOf(const Place(PlaceKind.library)), '/library');
    expect(locationOf(const Place(PlaceKind.settings)), '/settings');
    expect(
      locationOf(const Place(PlaceKind.thread, host: 'local', id: 'a-1')),
      '/thread/local/a-1',
    );
    expect(locationOf(Place.marshalDraft('d-1')), '/marshal/new/d-1');
  });

  test('a trailing slash and a fragment are ignored', () {
    expect(placeOf(Uri.parse('/inbox/')), const Place(PlaceKind.inbox));
    expect(
      placeOf(Uri.parse('/inbox?filter=blocking')),
      const Place(PlaceKind.inbox),
    );
    expect(
      placeOf(Uri.parse('/thread/local/a-1#top')),
      const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
    );
    expect(placeOf(Uri.parse('')), const Place.floor());
    expect(placeOf(Uri.parse('/')), const Place.floor());
  });

  test('a floor item link parses', () {
    expect(placeOf(Uri.parse('/floor?item=wo-answer')).floorItem, (
      host: floorLocalHost,
      id: 'wo-answer',
    ));
    expect(placeOf(Uri.parse('/floor?item=strix/wo-answer')).floorItem, (
      host: 'strix',
      id: 'wo-answer',
    ));
  });

  test('a thread named without its host is still the thread', () {
    expect(
      placeOf(Uri.parse('/thread/a-1')),
      const Place(PlaceKind.thread, id: 'a-1'),
    );
  });

  test('the legacy #runs/<id> hash lands on its thread', () {
    expect(
      placeOf(Uri.parse('/#runs/a-1')),
      const Place(PlaceKind.thread, id: 'a-1'),
    );
    expect(
      placeOf(Uri.parse('#runs/a-1')),
      const Place(PlaceKind.thread, id: 'a-1'),
    );
  });

  test('an unknown path opens the floor', () {
    for (final path in const [
      '/nothing',
      '/inbox/extra',
      '/project',
      '/floor/a-host/an-id',
      '/floor?nope=1',
      '/pulls/today',
    ]) {
      expect(placeOf(Uri.parse(path)), const Place.floor(), reason: path);
    }
  });
}

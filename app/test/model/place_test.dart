import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';

/// The places are the URL path under the studio's base (F2 decision 4), so
/// the parser and the formatter must be one inverse pair: a reload, a Back
/// button and a pasted deep link all land on the place they name.
void main() {
  const everyPlace = [
    Place.floor(),
    Place.overview(),
    Place(PlaceKind.inbox),
    Place(PlaceKind.pulls),
    Place(PlaceKind.automations),
    Place(PlaceKind.library),
    Place(PlaceKind.settings),
    Place(PlaceKind.chats),
    Place(PlaceKind.more),
    Place(PlaceKind.project, id: '/home/u/alpha'),
    Place(PlaceKind.thread, host: 'local', id: 'a-1'),
    // A draft New opened names no host; one Ask Marshal started names the
    // item's host, so the conversation opens on the daemon that holds it
    // (factory-manager D10).
    Place.marshalDraft('marshal-about-1'),
    Place.marshalDraft('marshal-about-2', host: 'strix'),
    Place.threads(),
  ];

  test('place round trips', () {
    for (final place in everyPlace) {
      final path = formatPlace(place);
      expect(parsePlace(path), place, reason: path);
    }
  });

  test('parses /now', () {
    expect(parsePlace('/now'), const Place.now());
    expect(formatPlace(const Place.now()), '/now');
  });

  test('parses a selection', () {
    final place = parsePlace('/now/studio-box/wo-1');
    expect(place, Place.now(host: 'studio-box', id: 'wo-1'));
    expect(formatPlace(place), '/now/studio-box/wo-1');
  });

  test('round-trips show=needs', () {
    final place = parsePlace('/now?show=needs');
    expect(place, const Place.now(show: 'needs'));
    expect(place.showNeeds, isTrue);
    expect(formatPlace(place), '/now?show=needs');
  });

  test('round-trips show=triage', () {
    for (final path in [
      '/now?show=triage',
      '/now/studio-box/q-1?show=triage',
    ]) {
      final place = parsePlace(path);
      expect(place.showTriage, isTrue, reason: path);
      expect(formatPlace(place), path);
    }
    expect(
      parsePlace('/now/studio-box/q-1?show=triage'),
      Place.now(host: 'studio-box', id: 'q-1', show: 'triage'),
    );
  });

  test('a project root that needs encoding round trips', () {
    const roots = [
      '/home/u/alpha beta', // a space
      '/home/u/alpha#beta', // a fragment character
      '/home/u/alpha:beta', // a colon
      '/home/u/alpha+beta', // a plus
      '/home/u/ünïcode', // non-ASCII
      '/home/u/alpha/', // a trailing slash
      '/', // the filesystem's root, all slash
    ];
    for (final root in roots) {
      final place = Place(PlaceKind.project, id: root);
      final path = formatPlace(place);
      expect(parsePlace(path), place, reason: path);
    }
    // The encoding that keeps the root one segment, whatever it holds.
    expect(
      formatPlace(const Place(PlaceKind.project, id: '/srv/old one #2/')),
      '/project/%2Fsrv%2Fold%20one%20%232%2F',
    );
  });

  test('the paths are the ones the design names', () {
    expect(formatPlace(const Place.floor()), '/work');
    expect(formatPlace(Place.work(view: 'timeline')), '/work?view=timeline');
    expect(formatPlace(const Place.overview()), '/overview');
    expect(formatPlace(const Place(PlaceKind.inbox)), '/inbox');
    expect(formatPlace(const Place(PlaceKind.pulls)), '/pulls');
    expect(formatPlace(const Place(PlaceKind.automations)), '/automations');
    expect(formatPlace(const Place(PlaceKind.library)), '/library');
    expect(formatPlace(const Place(PlaceKind.settings)), '/settings');
    expect(
      formatPlace(const Place(PlaceKind.project, id: '/home/u/alpha')),
      '/project/%2Fhome%2Fu%2Falpha',
      reason: 'a project id is a path, so it is encoded into one segment',
    );
    expect(
      formatPlace(const Place(PlaceKind.thread, host: 'local', id: 'a-1')),
      '/thread/local/a-1',
    );
    expect(
      formatPlace(Place.marshalDraft('d-1')),
      '/marshal/new/d-1',
      reason: 'a draft opened from New names the selected host, not one',
    );
    expect(
      formatPlace(Place.marshalDraft('d-1', host: 'strix')),
      '/marshal/strix/new/d-1',
      reason: 'a draft Ask Marshal started names the item\'s host',
    );
  });

  test('a task and a draft route round trip with their host', () {
    const tasks = [
      Place.marshal(),
      Place.marshal(host: 'strix'),
      Place.marshal(id: 'a-1'),
      Place.marshal(host: 'local', id: 'a-1'),
      Place.marshalDraft('d-1'),
      Place.marshalDraft('d-1', host: 'local'),
      Place.marshalDraft('d-1', host: 'strix'),
    ];
    for (final place in tasks) {
      final path = formatPlace(place);
      expect(parsePlace(path), place, reason: path);
    }
    expect(
      formatPlace(const Place.marshal(host: 'local', id: 'a-1')),
      '/marshal/local/a-1',
    );
    expect(
      formatPlace(Place.marshalDraft('d-1', host: 'strix')),
      '/marshal/strix/new/d-1',
    );
    // A direct task route names its host, so the same id on another daemon
    // is a different task rather than a guess.
    expect(
      parsePlace('/marshal/box/a-1'),
      const Place.marshal(host: 'box', id: 'a-1'),
    );
  });

  test('the threads address is read back as it was written', () {
    expect(parsePlace('/marshal/threads'), const Place.threads());
    expect(formatPlace(const Place.threads()), '/marshal/threads');
    expect(const Place.threads().threadList, isTrue);
    expect(const Place.marshal().threadList, isFalse);
  });

  test('a link to a thread opens the thread', () {
    expect(
      parsePlace('/marshal/thread/local/t-1'),
      const Place.talk(host: 'local', id: 't-1'),
    );
    expect(
      formatPlace(const Place.talk(host: 'local', id: 't-1')),
      '/marshal/thread/local/t-1',
    );
  });

  test('unknown path is floor', () {
    for (final path in const [
      '/nothing',
      '/inbox/extra',
      '/project',
      '/thread/local/a-1/step',
      '/pulls/today',
    ]) {
      expect(parsePlace(path), const Place.floor(), reason: path);
    }
    // A malformed escape cannot name a place either.
    expect(parsePlace('/project/%ZZ'), const Place.floor());
  });

  test('a thread named without its host is still the thread', () {
    // A link written for the one-bridge Studio named a thread and no host
    // (F8 decision 2); the shell asks the fleet which host answers for it.
    const place = Place(PlaceKind.thread, id: 'a-1');

    expect(parsePlace('/thread/a-1'), place);
    expect(formatPlace(place), '/thread/a-1');
    expect(
      everyPlace,
      isNot(contains(place)),
      reason: 'the round-trip list names hosts, as this build writes them',
    );
  });

  test('a trailing slash, a query and a fragment are ignored', () {
    expect(parsePlace('/inbox/'), const Place(PlaceKind.inbox));
    expect(parsePlace('/inbox?filter=blocking'), const Place(PlaceKind.inbox));
    expect(
      parsePlace('/thread/local/a-1#top'),
      const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
    );
    expect(parsePlace(''), const Place.floor());
    expect(parsePlace('/'), const Place.floor());
    expect(parsePlace('/floor'), const Place.floor());
    expect(parsePlace('/overview'), const Place.overview());
  });

  test('a floor item link parses', () {
    // floor-attention D10: a notification points at the item it is about, so a
    // tap lands on the ask rather than on the list.
    final place = parsePlace('/floor?item=wo-answer');
    expect(place.kind, PlaceKind.floor);
    expect(place.floorItem, (host: floorLocalHost, id: 'wo-answer'));

    // Work writes the item into the path, the way Now does.
    expect(formatPlace(place), '/work/local/wo-answer');
    expect(
      formatPlace(Place.floorWithItem(floorLocalHost, 'wo-answer')),
      '/work/local/wo-answer',
    );
  });

  test("a remote host's item link keeps the host", () {
    final place = parsePlace('/floor?item=strix/wo-answer');
    expect(place.floorItem, (host: 'strix', id: 'wo-answer'));
    expect(formatPlace(place), '/work/strix/wo-answer');
    // A host and an id that need encoding stay one host and one id.
    final encoded = Place.floorWithItem('a b', 'x/y');
    expect(encoded.floorItem, (host: 'a b', id: 'x/y'));
    expect(parsePlace(formatPlace(encoded)).floorItem, (
      host: 'a b',
      id: 'x/y',
    ));
  });

  test('an unknown query key is still dropped', () {
    // The link keys this build honours are kept and no others, so a query a
    // person adds by hand does not make a link a different place.
    final place = parsePlace('/floor?item=wo-1&w=docked&t=changes&nope=1');
    expect(place.floorItem, (host: floorLocalHost, id: 'wo-1'));
    expect(place.query.keys.toSet(), {linkWidthKey, linkTabKey});
    expect(parsePlace('/floor?nope=1'), const Place.floor());
    expect(const Place.floor().floorItem, isNull);
    // A place that is not the Floor names no item, whatever its query says.
    expect(
      const Place(PlaceKind.inbox, query: {linkItemKey: 'wo-1'}).floorItem,
      isNull,
    );
  });

  test('parses /work with a selection', () {
    final place = parsePlace('/work/strix/wo-answer');
    expect(place.kind, PlaceKind.work);
    expect(place.floorItem, (host: 'strix', id: 'wo-answer'));
    expect(place, Place.work(host: 'strix', id: 'wo-answer'));
    expect(parsePlace('/work'), const Place.floor());
    expect(parsePlace('/work/only-one'), const Place.floor());
    // An id with a slash of its own stays one id, through the path.
    final odd = Place.work(host: 'a b', id: 'x/y');
    expect(parsePlace(formatPlace(odd)), odd);
  });

  test('parses /work with a view', () {
    final place = parsePlace('/work?view=timeline');
    expect(place.workView, 'timeline');
    expect(formatPlace(place), '/work?view=timeline');
    expect(parsePlace('/work?view=queue').workView, 'queue');
    expect(parsePlace('/work').workView, isNull);
    // A selection keeps its view.
    final both = Place.work(host: 'local', id: 'wo-1', view: 'queue');
    expect(parsePlace(formatPlace(both)), both);
  });
}

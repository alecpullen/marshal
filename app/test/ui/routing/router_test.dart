import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/routing/router.dart';
import 'package:marshal_app/src/ui/routing/routes.dart';
import 'package:marshal_app/src/ui/shell/placeholder.dart';

import '../../support/screens.dart' show shellNavFor;

/// The Studio's router (architecture.md §3, §3.3 A4): every place opens from
/// its URL, back returns to the place before it, and a path naming no place
/// opens the start page.
void main() {
  Widget buildPlace(BuildContext context, Place place) =>
      Text('${placeTitle(place, shellNavFor(place))} ${locationOf(place)}');

  /// One router, pumped as the app pumps it.
  Future<void> pumpRouter(WidgetTester tester, GoRouter router) async {
    await tester.pumpWidget(
      EmberApp.router(brightness: Brightness.light, routerConfig: router),
    );
    await tester.pumpAndSettle();
  }

  String labelOf(Place place) =>
      '${placeTitle(place, shellNavFor(place))} ${locationOf(place)}';

  testWidgets('every place opens from its URL', (tester) async {
    final router = studioRouter(
      initial: const Place.floor(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    for (final place in <Place>[
      Place.floor(),
      Place.now(),
      Place.now(host: 'studio-box', id: 'wo-1'),
      Place.now(show: 'needs'),
      Place(PlaceKind.pulls),
      Place(PlaceKind.automations),
      Place(PlaceKind.automations, section: 'schedules'),
      Place(PlaceKind.library),
      Place(PlaceKind.library, section: 'memory'),
      Place(PlaceKind.settings),
      Place(PlaceKind.settings, section: 'general'),
      Place(PlaceKind.project, id: '/home/u/alpha'),
      Place(PlaceKind.project, host: 'local', id: '/home/u/alpha'),
      Place(PlaceKind.chats),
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
    ]) {
      final location = locationOf(place);
      router.go(location);
      await tester.pumpAndSettle();
      expect(find.text(labelOf(place)), findsOneWidget, reason: location);
    }
  });

  testWidgets('back returns to the previous place', (tester) async {
    final router = studioRouter(
      initial: const Place.floor(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);
    expect(find.text(labelOf(const Place.floor())), findsOneWidget);

    router.push('/floor?item=wo-1');
    await tester.pumpAndSettle();
    expect(
      find.text(labelOf(Place.floorWithItem('local', 'wo-1'))),
      findsOneWidget,
    );

    router.pop();
    await tester.pumpAndSettle();
    expect(find.text(labelOf(const Place.floor())), findsOneWidget);
  });

  testWidgets('an unknown path opens the start page', (tester) async {
    final router = studioRouter(
      initial: const Place.floor(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    router.go('/nothing');
    await tester.pumpAndSettle();
    expect(find.text(labelOf(const Place.floor())), findsOneWidget);
  });

  testWidgets('an old conversation link lands on its Agents address', (
    tester,
  ) async {
    final router = studioRouter(
      initial: const Place.floor(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    for (final (old, written) in const [
      ('/chats', '/agents'),
      ('/conversation', '/agents/new'),
      ('/conversation/%2Fhome%2Fu%2Falpha', '/agents/%2Fhome%2Fu%2Falpha'),
      (
        '/conversation/strix/%2Fhome%2Fu%2Falpha?w=400',
        '/agents/strix/%2Fhome%2Fu%2Falpha?w=400',
      ),
    ]) {
      router.go(old);
      await tester.pumpAndSettle();
      expect(
        router.routeInformationProvider.value.uri.toString(),
        written,
        reason: old,
      );
      expect(find.text(labelOf(parsePlace(written))), findsOneWidget);
    }
  });

  testWidgets('overview redirects to now', (tester) async {
    final router = studioRouter(
      initial: const Place.floor(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    router.go('/overview');
    await tester.pumpAndSettle();
    expect(find.text(labelOf(const Place.now())), findsOneWidget);
    expect(find.text(labelOf(const Place.overview())), findsNothing);
  });

  testWidgets('inbox redirects to now with needs shown', (tester) async {
    final router = studioRouter(
      initial: const Place.floor(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    router.go('/inbox');
    await tester.pumpAndSettle();
    expect(find.text(labelOf(const Place.now(show: 'needs'))), findsOneWidget);
  });

  testWidgets('the start page is now', (tester) async {
    final router = studioRouter(
      initial: const Place.floor(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    router.go('/');
    await tester.pumpAndSettle();
    expect(find.text(labelOf(const Place.now())), findsOneWidget);
  });

  testWidgets('an old inbox link still opens', (tester) async {
    final router = studioRouter(
      initial: const Place.floor(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    router.go('/inbox/a-1');
    await tester.pumpAndSettle();
    expect(find.text(labelOf(const Place.now(show: 'needs'))), findsOneWidget);
  });

  testWidgets('floor redirects to work', (tester) async {
    final router = studioRouter(
      initial: const Place.now(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    router.go('/floor');
    await tester.pumpAndSettle();
    expect(find.text(labelOf(const Place.floor())), findsOneWidget);
    expect(locationOf(const Place.floor()), '/work');
    expect(router.routerDelegate.currentConfiguration.uri.toString(), '/work');
  });

  testWidgets('a floor item link opens the work item', (tester) async {
    final router = studioRouter(
      initial: const Place.now(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    for (final (old, want) in const [
      ('/floor/strix/wo-1', '/work/strix/wo-1'),
      ('/floor?item=wo-1', '/work/local/wo-1'),
      ('/floor?item=strix/wo-1', '/work/strix/wo-1'),
      ('/floor?view=timeline', '/work?view=timeline'),
      ('/floor?item=strix/wo-1&view=queue', '/work/strix/wo-1?view=queue'),
    ]) {
      router.go(old);
      await tester.pumpAndSettle();
      expect(
        router.routerDelegate.currentConfiguration.uri.toString(),
        want,
        reason: old,
      );
      expect(find.text(labelOf(parsePlace(want))), findsOneWidget);
    }
  });

  testWidgets('every place is the one page, so a switch or a selection pushes '
      'none', (tester) async {
    final router = studioRouter(
      initial: const Place.now(),
      buildPlace: buildPlace,
    );
    addTearDown(router.dispose);
    await pumpRouter(tester, router);

    for (final location in const [
      '/now/strix/wo-1',
      '/work',
      '/work/strix/wo-1',
      '/pulls',
      '/now',
      '/floor/strix/wo-1',
    ]) {
      router.go(location);
      await tester.pumpAndSettle();
      // One match, so the framework's own page transition has nothing to run:
      // the place slides inside the shell instead (`PlaceSlide`).
      expect(
        router.routerDelegate.currentConfiguration.matches,
        hasLength(1),
        reason: location,
      );
      expect(find.byType(Text), findsOneWidget, reason: location);
    }
  });
}

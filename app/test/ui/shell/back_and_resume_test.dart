import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../support/fake_services.dart';

/// Native apps 3, task 2: a phone that is used every day.
///
/// Android's back gesture goes back inside the Studio before it leaves the app,
/// and the app coming back to the foreground reconnects what the background
/// dropped and reads the fleet once. Neither needs a host: both are the
/// screen's own behaviour, so the fixture is a fleet that lists none.
void main() {
  /// The fleet the Studio is drawn over: no host, which is enough to walk
  /// between places.
  late HostRegistry hosts;
  late FleetStore store;
  late InboxModel inbox;

  setUp(() {
    hosts = HostRegistry(discovery: () async => const []);
    store = FleetStore(hosts);
    inbox = InboxModel(
      store,
      client: (host) => throw StateError('no host answers'),
    );
  });

  tearDown(() {
    inbox.dispose();
    store.dispose();
    hosts.dispose();
  });

  /// Draws the Studio at [place], with what a test wants to observe.
  Future<void> pump(
    WidgetTester tester, {
    Place place = const Place.floor(),
    Future<void> Function()? read,
    Future<void> Function()? onResumed,
  }) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: store,
            inbox: inbox,
            read: read,
            onResumed: onResumed,
          ),
          initialPlace: place,
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
  }

  /// The place the Studio is showing.
  Place placeOf(WidgetTester tester) =>
      tester.widget<Shell>(find.byType(Shell)).place;

  /// Whether the gesture is the platform's at this place — the app's own
  /// `PopScope`, not the route's (which is higher up, so the nearest wins).
  bool canLeave(WidgetTester tester) {
    final found = find
        .ancestor(
          of: find.byType(Shell),
          matching: find.byWidgetPredicate((widget) => widget is PopScope),
        )
        .first;
    return (tester.widget(found) as PopScope).canPop;
  }

  /// Back, as Android delivers it.
  Future<void> back(WidgetTester tester) async {
    await tester.binding.handlePopRoute();
    await tester.pump();
    await tester.pump();
  }

  /// This test is the platform Android says it is.
  void android() {
    debugDefaultTargetPlatformOverride = TargetPlatform.android;
    addTearDown(() => debugDefaultTargetPlatformOverride = null);
  }

  testWidgets('back from a place goes to the Floor, and does not leave', (
    tester,
  ) async {
    android();
    await pump(tester, place: const Place(PlaceKind.overview));

    expect(placeOf(tester).kind, PlaceKind.overview);
    expect(
      canLeave(tester),
      isFalse,
      reason: 'there is a place behind this one, so the app is not closed',
    );

    await back(tester);

    expect(placeOf(tester).kind, PlaceKind.floor);
    expect(canLeave(tester), isTrue, reason: 'the Floor is the app\'s root');
  });

  testWidgets('back from Settings returns to the place it was entered from', (
    tester,
  ) async {
    android();
    await pump(tester, place: const Place(PlaceKind.overview));

    await tester.tap(find.byTooltip('Settings'));
    await tester.pump();
    expect(placeOf(tester).kind, PlaceKind.settings);

    await back(tester);

    expect(
      placeOf(tester).kind,
      PlaceKind.overview,
      reason: 'Settings is a place with a place behind it, not a root',
    );
  });

  testWidgets('back at the Floor is the platform\'s: the app may leave', (
    tester,
  ) async {
    android();
    await pump(tester);

    expect(placeOf(tester).kind, PlaceKind.floor);
    expect(
      canLeave(tester),
      isTrue,
      reason: 'nothing is behind the Floor, so the gesture closes the app',
    );
  });

  testWidgets('elsewhere Back stays the platform\'s, as the browser needs it', (
    tester,
  ) async {
    // A browser walks the places its address wrote, so the Studio does not
    // intercept Back there; a desktop window has no gesture at all. The test
    // binding reports Android unless a test says otherwise, so this one says.
    debugDefaultTargetPlatformOverride = TargetPlatform.linux;
    addTearDown(() => debugDefaultTargetPlatformOverride = null);
    await pump(tester, place: const Place(PlaceKind.overview));

    expect(canLeave(tester), isTrue);
  });

  testWidgets('coming back to the foreground reconnects, and reads once', (
    tester,
  ) async {
    var reconnects = 0;
    var reads = 0;
    await pump(
      tester,
      read: () async => reads++,
      onResumed: () async => reconnects++,
    );
    final readsBefore = reads;

    // The sequence a device's return from the background produces. The
    // framework does not deliver only the states a platform reports: it walks
    // the ones in between and notifies each, so on a desktop restore and on the
    // web this is `hidden → inactive → resumed`, and Android's own walk adds
    // `hidden` and `inactive` before `resumed` too.
    for (final state in const [
      AppLifecycleState.paused,
      AppLifecycleState.hidden,
      AppLifecycleState.inactive,
    ]) {
      tester.binding.handleAppLifecycleStateChanged(state);
      await tester.pump();
    }
    expect(reconnects, 0, reason: 'nothing is dialled while the app is away');

    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pump();
    await tester.pump();

    expect(reconnects, 1, reason: 'the background dropped the streams once');
    expect(
      reads,
      readsBefore + 1,
      reason: 'the Floor is read once, not reloaded',
    );
    expect(
      placeOf(tester).kind,
      PlaceKind.floor,
      reason: 'the app opens where the person left it',
    );
  });

  testWidgets('a regained focus alone reconnects nothing', (tester) async {
    // An alt-tab on a desktop and a browser tab clicked again both report
    // `inactive → resumed`, with no backgrounding before them. Redialling every
    // host's stream and re-reading the fleet on each of those would make an app
    // that reconnects whenever a window is clicked.
    var reconnects = 0;
    var reads = 0;
    await pump(
      tester,
      read: () async => reads++,
      onResumed: () async => reconnects++,
    );
    final readsBefore = reads;

    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    await tester.pump();
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pump();
    await tester.pump();

    expect(reconnects, 0, reason: 'a regained focus does not redial a stream');
    expect(reads, readsBefore, reason: 'and reads nothing again');
  });

  testWidgets('the background is not consumed by a focus regained inside it', (
    tester,
  ) async {
    // A phone that is backgrounded and then merely loses focus again before it
    // comes back must still count the return: the flag is set by the
    // backgrounding and cleared only by the resume it answers.
    //
    // The framework walks the states in between and notifies each, and
    // `AppLifecycleListener` — which the bar's search field registers — only
    // accepts a walk through `hidden` after `paused`, so the sequence is the
    // one a device produces.
    var reconnects = 0;
    await pump(tester, onResumed: () async => reconnects++);

    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.paused);
    await tester.pump();
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    await tester.pump();
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    await tester.pump();
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pump();
    await tester.pump();

    expect(reconnects, 1);
  });
}

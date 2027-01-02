import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/draft_review.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/factory/draft_review_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/places/review_place.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/kit.dart';

/// The review page over the factory store: its address, stepping through the
/// drafts that wait, and what approving and leaving one does.
void main() {
  test('a review has its own address', () {
    for (final place in const [
      Place.review(),
      Place.review(host: 'local', id: 'wo-1'),
    ]) {
      final read = parsePlace(formatPlace(place));
      expect(read.kind, PlaceKind.review);
      expect((read.host, read.id), (place.host, place.id));
    }
    expect(
      formatPlace(const Place.review(host: 'local', id: 'wo-1')),
      '/review/local/wo-1',
    );
  });

  testWidgets('approve sends the command and moves to the next draft', (
    tester,
  ) async {
    final drafts = [
      factoryItem(id: 'wo-1', title: 'First draft', state: 'draft'),
      factoryItem(id: 'wo-2', title: 'Second draft', state: 'draft'),
    ];
    final opened = <DraftRef>[];
    late ModelFixture fixture;
    late FactoryStore store;
    Future<void> settle() async {
      for (var i = 0; i < 5; i++) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 40)),
        );
        await tester.pump();
      }
    }

    await tester.runAsync(() async {
      fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: drafts,
        ),
      ]);
      for (final item in drafts) {
        fixture.bridges['local']!.reply(
          'POST',
          '/api/factory/items/${item.id}/commands',
          FakeReply(
            200,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode({'item': item.toJson()}),
          ),
        );
      }
      store = FactoryStore(fixture.registry, now: fixture.clock.now);
      await store.refresh('local');
    });
    addTearDown(store.dispose);

    await pumpKit(
      tester,
      ReviewPlace(
        factory: store,
        host: 'local',
        id: 'wo-1',
        onOpen: opened.add,
        onClose: () {},
      ),
      width: 1200,
      height: 900,
    );
    await settle();
    expect(find.text('First draft'), findsOneWidget);

    await tester.tap(find.text('Not now'));
    expect(opened.single, (host: 'local', id: 'wo-2'));

    await tester.tap(find.text('Approve and start'));
    await settle();
    final post = fixture
        .requests('local')
        .lastWhere((request) => request.method == 'POST');
    expect((jsonDecode(post.body) as Map)['kind'], 'approve');
    expect(opened.length, 2);
    expect(opened.last, (host: 'local', id: 'wo-2'));

    // Unmounted here, so the page's timers stop before the test ends.
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('an address that names no draft says so instead of loading', (
    tester,
  ) async {
    late FactoryStore store;
    await tester.runAsync(() async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
      ]);
      store = FactoryStore(fixture.registry, now: fixture.clock.now);
      await store.refresh('local');
    });
    addTearDown(store.dispose);

    Future<void> show(String host) async {
      await pumpKit(
        tester,
        ReviewPlace(
          key: ValueKey(host),
          factory: store,
          host: host,
          id: 'wo-gone',
          onOpen: (_) {},
          onClose: () {},
        ),
        width: 1200,
        height: 900,
      );
      for (var i = 0; i < 5; i++) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 40)),
        );
        await tester.pump();
      }
    }

    await show('nowhere');
    expect(find.text('There is no host called nowhere here'), findsOneWidget);
    expect(find.text('Close'), findsOneWidget);

    await show('local');
    expect(find.text('Try again'), findsOneWidget);

    await tester.pumpWidget(const SizedBox());
  });

  /// A store over [drafts] on one host, refreshed, with approve and discard
  /// answered as the bridge does.
  Future<(ModelFixture, FactoryStore)> storeWith(
    WidgetTester tester,
    List<FactoryItem> drafts,
  ) async {
    late ModelFixture fixture;
    late FactoryStore store;
    await tester.runAsync(() async {
      fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: drafts,
        ),
      ]);
      for (final item in drafts) {
        fixture.bridges['local']!.reply(
          'POST',
          '/api/factory/items/${item.id}/commands',
          FakeReply(
            200,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode({'item': item.toJson()}),
          ),
        );
      }
      store = FactoryStore(fixture.registry, now: fixture.clock.now);
      await store.refresh('local');
    });
    addTearDown(store.dispose);
    return (fixture, store);
  }

  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 5; i++) {
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 40)),
      );
      await tester.pump();
    }
  }

  testWidgets('approving the last draft closes the review', (tester) async {
    final (_, store) = await storeWith(tester, [
      factoryItem(id: 'wo-1', title: 'Only draft', state: 'draft'),
    ]);
    var closed = 0;
    await pumpKit(
      tester,
      ReviewPlace(
        factory: store,
        host: 'local',
        id: 'wo-1',
        onOpen: (_) => fail('no other draft waits'),
        onClose: () => closed++,
      ),
      width: 1200,
      height: 900,
    );
    await settle(tester);
    await tester.tap(find.text('Approve and start'));
    await settle(tester);
    expect(closed, 1);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('Not now on the only draft closes the review', (tester) async {
    final (_, store) = await storeWith(tester, [
      factoryItem(id: 'wo-1', title: 'Only draft', state: 'draft'),
    ]);
    var closed = 0;
    await pumpKit(
      tester,
      ReviewPlace(
        factory: store,
        host: 'local',
        id: 'wo-1',
        onOpen: (_) => fail('no other draft waits'),
        onClose: () => closed++,
      ),
      width: 1200,
      height: 900,
    );
    await settle(tester);
    await tester.tap(find.text('Not now'));
    await tester.pump();
    expect(closed, 1);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('the header and the body name the same draft after a step', (
    tester,
  ) async {
    final (_, store) = await storeWith(tester, [
      factoryItem(id: 'wo-1', title: 'First draft', state: 'draft'),
      factoryItem(id: 'wo-2', title: 'Second draft', state: 'draft'),
    ]);
    final steps = ValueNotifier<DraftReviewSteps?>(null);
    addTearDown(steps.dispose);
    var host = 'local';
    var id = 'wo-1';
    await pumpKit(
      tester,
      StatefulBuilder(
        builder: (context, setState) => Column(
          children: [
            ValueListenableBuilder<DraftReviewSteps?>(
              valueListenable: steps,
              builder: (context, value, _) => value ?? const SizedBox.shrink(),
            ),
            Expanded(
              child: ReviewPlace(
                factory: store,
                host: host,
                id: id,
                steps: steps,
                onOpen: (draft) => setState(() {
                  host = draft.host;
                  id = draft.id;
                }),
                onClose: () {},
              ),
            ),
          ],
        ),
      ),
      width: 1200,
      height: 900,
    );
    await settle(tester);
    expect(find.text('1 of 2'), findsOneWidget);
    expect(find.text('First draft'), findsOneWidget);

    await tester.tap(
      find
          .byWidgetPredicate((w) => w is Tip && w.message == 'Next draft')
          .first,
    );
    await settle(tester);
    expect(find.text('2 of 2'), findsOneWidget);
    expect(find.text('Second draft'), findsOneWidget);
    expect(find.text('First draft'), findsNothing);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('a review with one waiting draft offers no steps', (
    tester,
  ) async {
    final (_, store) = await storeWith(tester, [
      factoryItem(id: 'wo-1', title: 'Only draft', state: 'draft'),
    ]);
    final steps = ValueNotifier<DraftReviewSteps?>(null);
    addTearDown(steps.dispose);
    await pumpKit(
      tester,
      Column(
        children: [
          ValueListenableBuilder<DraftReviewSteps?>(
            valueListenable: steps,
            builder: (context, value, _) => value ?? const SizedBox.shrink(),
          ),
          Expanded(
            child: ReviewPlace(
              factory: store,
              host: 'local',
              id: 'wo-1',
              steps: steps,
              onOpen: (_) {},
              onClose: () {},
            ),
          ),
        ],
      ),
      width: 1200,
      height: 900,
    );
    await settle(tester);
    expect(find.text('Only draft'), findsOneWidget);
    expect(steps.value, isNull);
    expect(find.textContaining('of 1'), findsNothing);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('a draft that is not waiting offers no steps', (tester) async {
    final (_, store) = await storeWith(tester, [
      factoryItem(id: 'wo-1', title: 'First draft', state: 'draft'),
      factoryItem(id: 'wo-2', title: 'Second draft', state: 'draft'),
      factoryItem(id: 'wo-gone', title: 'Gone', state: 'implementing'),
    ]);
    final steps = ValueNotifier<DraftReviewSteps?>(null);
    addTearDown(steps.dispose);
    await pumpKit(
      tester,
      Column(
        children: [
          ValueListenableBuilder<DraftReviewSteps?>(
            valueListenable: steps,
            builder: (context, value, _) => value ?? const SizedBox.shrink(),
          ),
          Expanded(
            child: ReviewPlace(
              factory: store,
              host: 'local',
              id: 'wo-gone',
              steps: steps,
              onOpen: (_) {},
              onClose: () {},
            ),
          ),
        ],
      ),
      width: 1200,
      height: 900,
    );
    await settle(tester);
    expect(find.text('This is no longer a draft'), findsOneWidget);
    expect(steps.value, isNull);
    expect(find.textContaining('0 of'), findsNothing);
    await tester.pumpWidget(const SizedBox());
  });
}

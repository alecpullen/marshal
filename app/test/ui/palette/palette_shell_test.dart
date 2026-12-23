import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/search_popover.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';

/// The command palette (R7) through the Studio's production Shell: a
/// destructive action confirms without the palette closing its dialog, an
/// item opens from any place, the phone's search opens it full screen, and
/// "Search conversations for …" keeps the keyboard in the bar's search.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FactoryItemStatus status(
    String id, {
    String? waitingOn,
    String? cause,
    List<String>? actions,
  }) => FactoryItemStatus(
    itemID: id,
    actions: actions,
    cause: cause,
    waitingOn: waitingOn,
    waitingSince: now.subtract(const Duration(hours: 1)).toIso8601String(),
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: now.toIso8601String(),
  );

  FactoryItem stoppedItem() => factoryItem(
    id: 'wo-stopped',
    title: 'Restack after the rebase',
    state: 'needs_input',
    project: '/home/u/marshal',
    decision: FactoryDecision(
      id: 'dec-stop',
      kind: 'restack_conflict',
      question: '',
      reason: 'main moved 3 commits since the plan was approved',
      effectID: 'effect-1',
      createdAt: now.subtract(const Duration(hours: 5)).toIso8601String(),
    ),
    updatedAt: now.subtract(const Duration(hours: 5)),
  );

  FactoryItem readyItem() => factoryItem(
    id: 'wo-ready',
    title: 'Ready to merge',
    state: 'ready',
    project: '/home/u/marshal',
    prs: [factoryPR()],
    updatedAt: now.subtract(const Duration(minutes: 30)),
  );

  List<FactoryItem> items() => [stoppedItem(), readyItem()];

  Map<String, FactoryItemStatus> statuses() => {
    'wo-stopped': status(
      'wo-stopped',
      waitingOn: 'person',
      cause: 'restack_conflict',
      actions: ['retry', 'stop'],
    ),
    'wo-ready': status('wo-ready', waitingOn: 'person'),
  };

  Future<ModelFixture> pumpStudio(
    WidgetTester tester, {
    Place place = const Place.now(),
    double width = 1200,
  }) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [
            agent(id: 'a-1', project: '/home/u/marshal', name: 'The thread'),
          ],
          factoryItems: items(),
          factoryStatuses: statuses(),
        ),
      ], now: now),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(inbox.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inbox,
            factory: factory,
          ),
          initialPlace: place,
        ),
      ),
    );
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
    return fixture;
  }

  Place shellPlace(WidgetTester tester) =>
      tester.widget<Shell>(find.byType(Shell)).place;

  Future<void> sendMeta(WidgetTester tester, LogicalKeyboardKey key) async {
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(key);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 200));
    await tester.pump();
  }

  testWidgets('a palette action that confirms keeps its dialog', (
    tester,
  ) async {
    final fixture = await pumpStudio(
      tester,
      place: const Place.now(host: 'local', id: 'wo-stopped'),
    );

    await sendMeta(tester, LogicalKeyboardKey.keyK);
    expect(find.byType(CommandPalette), findsOneWidget);

    final pause = find.descendant(
      of: find.byType(CommandPalette),
      matching: find.text('Pause'),
    );
    expect(pause, findsOneWidget, reason: 'the stopped item offers Pause');
    await tester.tap(pause);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    // The palette closed itself and the confirmation it opened stays up; the
    // palette closing did not pop the dialog instead of itself.
    expect(find.byType(CommandPalette), findsNothing);
    expect(find.text('Stop the work?'), findsOneWidget);
    expect(
      fixture.requests('local').where((r) => r.method == 'POST'),
      isEmpty,
      reason: 'nothing is sent before the person confirms',
    );

    await tester.tap(find.text('Keep it running'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.text('Stop the work?'), findsNothing);
    expect(fixture.requests('local').where((r) => r.method == 'POST'), isEmpty);

    // And the palette opens again: it was not left stuck on the stack.
    await sendMeta(tester, LogicalKeyboardKey.keyK);
    expect(find.byType(CommandPalette), findsOneWidget);
  });

  testWidgets('a palette item opens from a place that is not Now or Work', (
    tester,
  ) async {
    await pumpStudio(tester, place: const Place(PlaceKind.settings));
    await sendMeta(tester, LogicalKeyboardKey.keyK);
    expect(find.byType(CommandPalette), findsOneWidget);

    final field = find.descendant(
      of: find.byType(CommandPalette),
      matching: find.byType(EditableText),
    );
    await tester.enterText(field, 'Ready to merge');
    await tester.pump();
    await tester.tap(
      find.descendant(
        of: find.byType(CommandPalette),
        matching: find.byWidgetPredicate(
          (widget) => widget is Text && widget.data == 'Ready to merge',
        ),
      ),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    final place = shellPlace(tester);
    expect(place.kind, PlaceKind.floor);
    expect(place.host, 'local');
    expect(place.id, 'wo-ready');
    expect(find.byType(CommandPalette), findsNothing);
  });

  testWidgets("the phone's search opens the palette full screen", (
    tester,
  ) async {
    await pumpStudio(tester, width: 390, place: const Place(PlaceKind.more));
    // The phone's tabs have no search button: More's Search row is the way in.
    await tester.tap(find.text('Search'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 200));

    expect(find.byType(CommandPalette), findsOneWidget);
    // Full screen on a phone: no floating card surface, just the page fill.
    expect(
      find.descendant(
        of: find.byType(CommandPalette),
        matching: find.byType(Surface),
      ),
      findsNothing,
    );
    final field = find.descendant(
      of: find.byType(CommandPalette),
      matching: find.byType(EditableText),
    );
    expect(tester.widget<EditableText>(field).focusNode.hasFocus, isTrue);
  });

  testWidgets('search conversations from the palette keeps the keyboard', (
    tester,
  ) async {
    // Settings draws the bar, whose search field the entry hands the query to.
    await pumpStudio(tester, place: const Place(PlaceKind.settings));
    await sendMeta(tester, LogicalKeyboardKey.keyK);
    expect(find.byType(CommandPalette), findsOneWidget);

    final paletteField = find.descendant(
      of: find.byType(CommandPalette),
      matching: find.byType(EditableText),
    );
    await tester.enterText(paletteField, 'alpha');
    await tester.pump();
    await tester.tap(
      find.descendant(
        of: find.byType(CommandPalette),
        matching: find.text('Search conversations for “alpha”'),
      ),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    await tester.pump();

    expect(find.byType(CommandPalette), findsNothing);
    final search = find.descendant(
      of: find.byType(SearchPopover),
      matching: find.byType(EditableText),
    );
    expect(tester.widget<EditableText>(search).controller.text, 'alpha');
    expect(
      tester.widget<EditableText>(search).focusNode.hasFocus,
      isTrue,
      reason: 'the query is ready to type on, not left behind the keyboard',
    );
  });
}

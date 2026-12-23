import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_list.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';

/// The list keys on Now and Work (R7), through the Studio's production Shell:
/// `j`/`k` move the selection as a click does and update the address, Enter
/// opens the full page, Escape closes the detail pane, and `a` takes the
/// selected row's primary action only when it is a single, non-destructive
/// choice. A text field keeps its letters.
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
    title: 'Ship the worker rack',
    state: 'ready',
    project: '/home/u/marshal',
    prs: [factoryPR()],
    updatedAt: now.subtract(const Duration(minutes: 30)),
  );

  FactoryItem checksItem() => factoryItem(
    id: 'wo-recover',
    title: 'Recover the lost outcome',
    state: 'needs_input',
    project: '/home/u/marshal',
    decision: FactoryDecision(
      id: 'dec-rec',
      kind: 'recovery',
      question: '',
      reason: 'the outcome of the last step is not known',
      effectID: 'effect-1',
      createdAt: now.subtract(const Duration(minutes: 10)).toIso8601String(),
    ),
    updatedAt: now.subtract(const Duration(minutes: 10)),
  );

  FactoryItem questionItem() => factoryItem(
    id: 'wo-question',
    title: 'Choose the next step',
    state: 'needs_input',
    project: '/home/u/marshal',
    decision: FactoryDecision(
      id: 'dec-q',
      kind: 'question',
      question: 'Which inspection should the worker run?',
      reason: 'the plan names both',
      effectID: 'effect-1',
      createdAt: now.subtract(const Duration(minutes: 20)).toIso8601String(),
    ),
    updatedAt: now.subtract(const Duration(minutes: 20)),
  );

  FactoryItem pausedItem() => factoryItem(
    id: 'wo-paused',
    title: 'Paused work',
    state: 'stopped',
    project: '/home/u/marshal',
    updatedAt: now.subtract(const Duration(hours: 2)),
  );

  List<FactoryItem> items() => [
    stoppedItem(),
    readyItem(),
    checksItem(),
    questionItem(),
    pausedItem(),
  ];

  Map<String, FactoryItemStatus> statuses() => {
    'wo-stopped': status(
      'wo-stopped',
      waitingOn: 'person',
      cause: 'restack_conflict',
      actions: ['retry', 'stop'],
    ),
    'wo-ready': status('wo-ready', waitingOn: 'person'),
    'wo-recover': status(
      'wo-recover',
      waitingOn: 'person',
      actions: ['reconcile'],
    ),
    'wo-question': status('wo-question', waitingOn: 'person'),
    'wo-paused': status(
      'wo-paused',
      waitingOn: 'person',
      actions: ['resume', 'close'],
    ),
  };

  Future<ModelFixture> pumpStudio(
    WidgetTester tester, {
    Place place = const Place.now(),
    String? replyItemId,
  }) async {
    tester.view.physicalSize = const Size(1440, 900);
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
    if (replyItemId != null) {
      final item = items().firstWhere((each) => each.id == replyItemId);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/$replyItemId/commands',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({'item': item.toJson()}),
        ),
      );
    }

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inbox,
            factory: factory,
            threadStore: (thread) => StackStore.seeded(
              StackSnapshot(
                sessionID: thread.id,
                rev: 0,
                roots: const [],
                nodes: const [],
              ),
            ),
          ),
          initialPlace: place,
        ),
      ),
    );
    // Let the fixture's streams and the screen's post-frame focus settle.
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

  Future<void> press(WidgetTester tester, LogicalKeyboardKey key) async {
    await tester.sendKeyEvent(key);
    await tester.pump();
  }

  testWidgets('the bar, the sidebar, the rail and Now say one need-you count', (
    tester,
  ) async {
    await pumpStudio(tester);
    final group = tester
        .widget<NowList>(find.byType(NowList))
        .groups
        .firstWhere((each) => each.kind == NowGroupKind.needsYou);
    final count = group.entries.length;
    expect(count, greaterThan(0));
    // A stopped item is in the fixture and is not counted.
    expect(
      tester
          .widget<NowList>(find.byType(NowList))
          .groups
          .any((each) => each.kind == NowGroupKind.stopped),
      isTrue,
    );

    int tray() => tester
        .widget<IconBtn>(
          find.descendant(
            of: find.byType(StudioBar),
            matching: find.byWidgetPredicate(
              (widget) => widget is IconBtn && widget.tooltip == 'Needs you',
            ),
          ),
        )
        .count!;
    int badge() => tester
        .widget<NavPanel>(find.byType(NavPanel))
        .items
        .firstWhere((item) => item.label == 'Now')
        .count!;

    expect(tray(), count);
    expect(badge(), count);
    expect(
      find.descendant(
        of: find.byType(StudioBar),
        matching: find.text('$count need you'),
      ),
      findsOneWidget,
    );

    // The rail badges the same number.
    await tester.tap(find.byTooltip('Collapse the navigation'));
    await tester.pump();
    await tester.pump();
    expect(tester.widget<NavPanel>(find.byType(NavPanel)).expanded, isFalse);
    expect(badge(), count);
    expect(tray(), count);
  });

  testWidgets('j selects the next row and updates the URL', (tester) async {
    await pumpStudio(tester);
    expect(shellPlace(tester).id, isNull);

    await press(tester, LogicalKeyboardKey.keyJ);
    final first = shellPlace(tester);
    expect(first.kind, PlaceKind.now);
    expect(first.id, isNotNull, reason: 'j selects the first row');
    expect(first.host, 'local');
    expect(tester.widget<NowPlace>(find.byType(NowPlace)).id, first.id);

    await press(tester, LogicalKeyboardKey.keyJ);
    final second = shellPlace(tester);
    expect(second.id, isNotNull);
    expect(second.id, isNot(first.id), reason: 'j moves to the next row');
    expect(tester.widget<NowPlace>(find.byType(NowPlace)).id, second.id);
  });

  testWidgets('k at the top stays put', (tester) async {
    await pumpStudio(tester);
    await press(tester, LogicalKeyboardKey.keyJ);
    final first = shellPlace(tester).id!;

    await press(tester, LogicalKeyboardKey.keyK);
    expect(shellPlace(tester).id, first);
  });

  testWidgets('enter opens the full page', (tester) async {
    await pumpStudio(
      tester,
      place: const Place.now(host: 'local', id: 'wo-stopped'),
    );

    await press(tester, LogicalKeyboardKey.enter);

    final place = shellPlace(tester);
    // A work item's page is under Work (studio-work-layout W6).
    expect(place.kind, PlaceKind.floor);
    expect(place.host, 'local');
    expect(place.id, 'wo-stopped');
  });

  testWidgets('escape closes the detail pane', (tester) async {
    await pumpStudio(
      tester,
      place: const Place.now(host: 'local', id: 'wo-stopped'),
    );
    expect(shellPlace(tester).id, 'wo-stopped');
    // The list holds the keyboard: a tap on its selected row focuses it.
    await tester.tap(
      find
          .descendant(of: find.byType(NowList), matching: find.byType(WorkRow))
          .first,
    );
    await tester.pump();

    await press(tester, LogicalKeyboardKey.escape);

    final place = shellPlace(tester);
    expect(place.kind, PlaceKind.now);
    expect(place.id, isNull, reason: 'Escape clears the selection');
  });

  testWidgets('the Work list takes the same keys', (tester) async {
    await pumpStudio(tester, place: Place.work());
    expect(shellPlace(tester).kind, PlaceKind.floor);

    await press(tester, LogicalKeyboardKey.keyJ);
    final selected = shellPlace(tester);
    expect(selected.kind, PlaceKind.floor);
    expect(selected.id, isNotNull, reason: 'j selects the first Work row');
    expect(selected.host, 'local');

    await press(tester, LogicalKeyboardKey.escape);
    final closed = shellPlace(tester);
    expect(closed.kind, PlaceKind.floor);
    expect(closed.id, isNull, reason: 'Escape clears the Work pane');
  });

  testWidgets('a answers a one-choice ask', (tester) async {
    final fixture = await pumpStudio(
      tester,
      place: const Place.now(host: 'local', id: 'wo-recover:recovery'),
      replyItemId: 'wo-recover',
    );

    await press(tester, LogicalKeyboardKey.keyA);
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();

    final posts = fixture
        .requests('local')
        .where(
          (request) =>
              request.method == 'POST' &&
              request.uri == '/api/factory/items/wo-recover/commands',
        )
        .toList();
    expect(posts, hasLength(1), reason: 'a presses the row\'s one action');
    final body = jsonDecode(posts.single.body) as Map<String, dynamic>;
    expect(body['kind'], 'recover');
  });

  testWidgets('a does not merge', (tester) async {
    final fixture = await pumpStudio(
      tester,
      place: const Place.now(host: 'local', id: 'wo-ready'),
      replyItemId: 'wo-ready',
    );

    await press(tester, LogicalKeyboardKey.keyA);
    await tester.pump();

    expect(find.text('Choose in the detail pane'), findsOneWidget);
    expect(
      fixture.requests('local').where((request) => request.method == 'POST'),
      isEmpty,
      reason: 'Merge and complete is destructive and more than one choice',
    );
  });

  testWidgets('a focused control in the list keeps Enter and the arrows', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    var cleared = 0;
    String? opened;
    final entry = NowEntry(
      host: 'local',
      id: 'wo-1',
      kind: NowGroupKind.stopped,
      title: 'Stopped work',
      sentence: 'It stopped',
      since: now,
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: NowList(
          groups: [
            NowGroup(NowGroupKind.stopped, [entry]),
          ],
          now: now,
          selectedHost: 'local',
          selectedId: 'wo-1',
          projectFilter: 'marshal',
          onClearProject: () => cleared++,
          onOpenFullPage: (each) => opened = each.id,
        ),
      ),
    );
    await tester.pump();
    await tester.pump();

    // The filter's button holds the keyboard, as Tab would leave it.
    Focus.of(
      tester.element(
        find.descendant(
          of: find.byType(BarFilter),
          matching: find.byIcon(Glyphs.xmark),
        ),
      ),
    ).requestFocus();
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();

    expect(cleared, 1, reason: 'Enter activates the focused control');
    expect(
      opened,
      isNull,
      reason: 'the list does not swallow Enter while a control has focus',
    );
  });

  testWidgets('letters typed in a field are not shortcuts', (tester) async {
    await pumpStudio(
      tester,
      place: const Place.now(host: 'local', id: 'wo-question:decision'),
    );
    final field = find
        .descendant(
          of: find.byType(NowPlace),
          matching: find.byType(EditableText),
        )
        .first;
    await tester.tap(field);
    await tester.pump();
    expect(tester.widget<EditableText>(field).focusNode.hasFocus, isTrue);

    await press(tester, LogicalKeyboardKey.keyJ);
    await press(tester, LogicalKeyboardKey.keyA);

    // The selected row did not move, and `a` did not ask for the detail pane.
    expect(shellPlace(tester).id, 'wo-question:decision');
    expect(find.text('Choose in the detail pane'), findsNothing);
    expect(tester.widget<EditableText>(field).focusNode.hasFocus, isTrue);
  });
}

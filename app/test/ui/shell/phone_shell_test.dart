import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostReach;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/floor/floor_timeline.dart';
import 'package:marshal_app/src/ui/floor/worker_page.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_detail.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';
import '../../support/inference.dart';
import '../../support/studio_app.dart';

/// The phone app through the Studio and its router, as `main.dart` builds it:
/// what a test hands a screen is not what production hands it.
void main() {
  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump(const Duration(milliseconds: 500));
  }

  FactoryItem workerItem({bool parked = false}) => factoryItem(
    id: 'wo-worker',
    title: 'Follow the worker',
    state: 'implementing',
    project: '/home/u/alpha',
    workers: [
      factoryWorker(
        agentId: 'ag-w',
        sessionId: 'sess-w',
        role: 'implementer',
        parked: parked,
      ),
    ],
    effects: [
      factoryEffect(
        'spawn',
        id: 'effect-implementer',
        status: 'completed',
        workerRole: 'implementer',
      ),
      factoryEffect(
        'implement',
        id: 'effect-step',
        status: 'dispatched',
        workerRole: 'implementer',
      ),
    ],
  );

  ParkedTranscriptStore loadingTranscript(String host, String agentId) =>
      ParkedTranscriptStore.preset(status: ParkedTranscriptStatus.loading);

  StackStore emptyThread(model.ThreadRef thread) => StackStore.seeded(
    StackSnapshot(
      sessionID: thread.id,
      rev: 1,
      roots: const [],
      nodes: const [],
    ),
  );

  FactoryItemStatus status(
    String id, {
    String? waitingOn,
    String? cause,
    List<String>? actions,
  }) => FactoryItemStatus(
    itemID: id,
    waitingOn: waitingOn,
    cause: cause,
    actions: actions,
    waitingSince: '2026-11-17T09:00:00Z',
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '',
  );

  Future<ModelFixture> pump(
    WidgetTester tester, {
    double width = 390,
    Place place = const Place.now(),
    List<FactoryItem> items = const [],
    Map<String, FactoryItemStatus> statuses = const {},
    InferenceModel? inference,
    StackStore Function(model.ThreadRef thread)? threadStore,
    ParkedTranscriptStore Function(String host, String agentId)?
    parkedTranscriptFor,
  }) async {
    tester.view.physicalSize = Size(width, 844);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final stopped = factoryItem(
      id: 'wo-rebase',
      title: 'Restack after the rebase',
      state: 'needs_input',
      decision: FactoryDecision(
        id: 'dec-rebase',
        kind: 'restack_conflict',
        question: '',
        reason: 'main moved 3 commits since the plan was approved',
        effectID: 'effect-1',
        createdAt: '2026-11-17T09:00:00Z',
      ),
    );
    final question = factoryItem(
      id: 'wo-shim',
      title: 'Restack the capture branch',
      state: 'needs_input',
      decision: FactoryDecision(
        id: 'dec-shim',
        kind: 'question',
        question: 'Should the capture branch keep the old shim?',
        reason: '',
        effectID: 'effect-2',
        createdAt: '2026-11-17T08:00:00Z',
        choices: const [
          FactoryChoice(label: 'Drop it'),
          FactoryChoice(label: 'Keep the shim'),
        ],
      ),
    );
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [agent(id: 'a-1', project: '/home/u/alpha')],
          factoryItems: [
            stopped,
            question,
            factoryItem(
              id: 'wo-paused',
              title: 'Paused for the freeze',
              state: 'stopped',
            ),
            ...items,
            for (var i = 0; i < 12; i++)
              factoryItem(id: 'wo-run-$i', title: 'Running order $i'),
          ],
          factoryStatuses: {
            ...statuses,
            'wo-rebase': status(
              'wo-rebase',
              waitingOn: 'person',
              cause: 'restack_conflict',
            ),
            'wo-paused': status(
              'wo-paused',
              actions: const ['resume', 'close'],
            ),
            for (var i = 0; i < 12; i++)
              'wo-run-$i': status('wo-run-$i', waitingOn: 'worker'),
          },
        ),
      ], now: DateTime.utc(2026, 11, 17, 12)),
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
    for (final (id, item) in [
      ('wo-rebase', stopped),
      ('wo-shim', question),
      (
        'wo-paused',
        factoryItem(
          id: 'wo-paused',
          title: 'Paused for the freeze',
          state: 'stopped',
        ),
      ),
    ]) {
      fixture.servePost(
        'local',
        '/api/factory/items/$id/commands',
        item.toJson(),
      );
    }
    await tester.pumpWidget(
      studioRouted(
        services: fakeServices(
          store: fixture.store,
          inbox: inbox,
          factory: factory,
          inference: inference,
          threadStore: threadStore,
          parkedTranscriptFor: parkedTranscriptFor,
        ),
        initialPlace: place,
        startPage: null,
      ),
    );
    await settle(tester);
    await tester.runAsync(() async {
      await eventually(
        () => fixture.requests('local').any((r) => r.uri == '/api/events'),
      );
      fixture.frames['local']!.write(': hb\n\n');
      await eventually(() => fixture.store.reach('local') == HostReach.live);
    });
    await settle(tester);
    return fixture;
  }

  Finder tab(String label) => find.descendant(
    of: find.byType(TabBarBottom),
    matching: find.text(label),
  );

  List<String> posts(ModelFixture fixture, String id) => [
    for (final r in fixture.requests('local'))
      if (r.method == 'POST' && r.uri == '/api/factory/items/$id/commands')
        r.body,
  ];

  double offset(WidgetTester tester) => tester
      .state<ScrollableState>(
        find
            .descendant(
              of: find.byType(LargeTitleScaffold),
              matching: find.byType(Scrollable),
            )
            .first,
      )
      .position
      .pixels;

  testWidgets('a row opens the item page over the tabs, and Back returns to '
      'the list where it was', (tester) async {
    await pump(tester);
    expect(find.byType(TabBarBottom), findsOneWidget);
    expect(
      tester.widgetList<WorkRow>(find.byType(WorkRow)).map((row) => row.form),
      everyElement(WorkRowForm.narrow),
    );

    await tester.drag(find.byType(CustomScrollView), const Offset(0, -200));
    await tester.pump(const Duration(milliseconds: 500));
    final at = offset(tester);
    expect(at, greaterThan(0));

    await tester.tap(find.text('Running order 1'));
    await settle(tester);
    expect(find.byType(WorkItemScreen), findsOneWidget);
    expect(find.byType(TabBarBottom), findsNothing);

    await tester.tap(find.byType(BackLink));
    await settle(tester);
    expect(find.byType(WorkItemScreen), findsNothing);
    expect(find.byType(TabBarBottom), findsOneWidget);
    expect(offset(tester), at);
  });

  testWidgets('each tab keeps its stack and its scroll', (tester) async {
    await pump(tester);
    await tester.drag(find.byType(CustomScrollView), const Offset(0, -200));
    await tester.pump(const Duration(milliseconds: 500));
    final at = offset(tester);

    await tester.tap(tab('Work'));
    await settle(tester);
    expect(find.byType(FloorScreen), findsOneWidget);
    await tester.tap(tab('Now'));
    await settle(tester);
    expect(find.byType(FloorScreen), findsNothing);
    expect(offset(tester), at);
  });

  testWidgets('the scroll is kept when the window crosses the phone width', (
    tester,
  ) async {
    await pump(tester);
    await tester.drag(find.byType(CustomScrollView), const Offset(0, -200));
    await tester.pump(const Duration(milliseconds: 500));
    final at = offset(tester);

    tester.view.physicalSize = const Size(1440, 500);
    await settle(tester);
    expect(find.byType(TabBarBottom), findsNothing);
    tester.view.physicalSize = const Size(390, 844);
    await settle(tester);
    expect(offset(tester), at);
  });

  testWidgets('tapping the current tab returns to its root', (tester) async {
    await pump(tester, place: const Place(PlaceKind.chats));
    await tester.tap(tab('More'));
    await settle(tester);
    expect(find.text('Automations'), findsOneWidget);
  });

  testWidgets('a settings link pushes over the tabs, with a way back', (
    tester,
  ) async {
    await pump(tester, place: const Place(PlaceKind.settings));
    expect(find.byType(TabBarBottom), findsNothing);
    await tester.tap(find.byTooltip('Back'));
    await settle(tester);
    expect(find.byType(TabBarBottom), findsOneWidget);
    expect(find.text('Automations'), findsOneWidget);
  });

  testWidgets('a full swipe on a stopped row retries through the factory, and '
      'the card says it over the list', (tester) async {
    final fixture = await pump(tester);
    await tester.drag(
      find.text('Restack after the rebase'),
      const Offset(-320, 0),
    );
    await settle(tester);
    expect(posts(fixture, 'wo-rebase'), hasLength(1));
    expect(find.byType(Sheet), findsOneWidget);
  });

  testWidgets('a long press offers every action, and Open opens the item', (
    tester,
  ) async {
    await pump(tester);
    await tester.longPress(find.text('Restack after the rebase'));
    await settle(tester);
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Retry'), findsOneWidget);
    await tester.tap(find.widgetWithText(Btn, 'Open'));
    await settle(tester);
    expect(find.byType(WorkItemScreen), findsOneWidget);
    expect(find.byType(NowDetail), findsNothing);
  });

  testWidgets('Work on a phone: narrow rows, the view switch and the workers', (
    tester,
  ) async {
    await pump(tester, place: Place.work());
    expect(find.byType(LargeTitleScaffold), findsOneWidget);
    expect(
      tester.widgetList<WorkRow>(find.byType(WorkRow)).map((row) => row.form),
      everyElement(WorkRowForm.narrow),
    );
    await tester.ensureVisible(find.text('Workers'));
    await tester.pump();
    await tester.tap(find.text('Workers'));
    await settle(tester);
    expect(find.byType(Sheet), findsOneWidget);
    await tester.tap(find.byTooltip('Close'));
    await settle(tester);

    await tester.drag(find.byType(CustomScrollView), const Offset(0, 2000));
    await tester.pump(const Duration(seconds: 1));
    await tester.tap(find.text('Timeline'));
    await settle(tester);
    expect(find.byType(FloorTimeline), findsOneWidget);
  });

  testWidgets('a paused item on Work resumes through the factory', (
    tester,
  ) async {
    final fixture = await pump(tester, place: Place.work());
    await tester.ensureVisible(find.text('Paused').first);
    await tester.pump();
    await tester.tap(find.text('Paused').first);
    await settle(tester);
    expect(find.widgetWithText(Btn, 'Close'), findsOneWidget);
    await tester.ensureVisible(find.widgetWithText(Btn, 'Resume'));
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Resume'));
    await settle(tester);
    expect(posts(fixture, 'wo-paused'), hasLength(1));
    expect(posts(fixture, 'wo-paused').single, contains('"kind":"resume"'));
  });

  testWidgets('a paused row\'s Close opens its form over the list', (
    tester,
  ) async {
    final fixture = await pump(tester, place: Place.work());
    await tester.ensureVisible(find.text('Paused').first);
    await tester.pump();
    await tester.tap(find.text('Paused').first);
    await settle(tester);
    await tester.ensureVisible(find.widgetWithText(Btn, 'Close'));
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Close'));
    await settle(tester);
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.byType(Field), findsOneWidget);
    expect(posts(fixture, 'wo-paused'), isEmpty);
  });

  testWidgets('a pinned button acts through the factory', (tester) async {
    final fixture = await pump(tester);
    await tester.tap(find.text('Restack after the rebase'));
    await settle(tester);
    await tester.tap(
      find.descendant(
        of: find.byType(ActionBar),
        matching: find.widgetWithText(Btn, 'Retry'),
      ),
    );
    await settle(tester);
    expect(posts(fixture, 'wo-rebase'), hasLength(1));
  });

  testWidgets('a pinned Close on a paused item shows its form on the card', (
    tester,
  ) async {
    final fixture = await pump(tester, place: Place.work());
    await tester.ensureVisible(find.text('Paused').first);
    await tester.pump();
    await tester.tap(find.text('Paused').first);
    await settle(tester);
    await tester.ensureVisible(find.text('Paused for the freeze'));
    await tester.pump();
    await tester.tap(find.text('Paused for the freeze'));
    await settle(tester);
    expect(find.byType(WorkItemScreen), findsOneWidget);
    await tester.tap(
      find.descendant(
        of: find.byType(ActionBar),
        matching: find.widgetWithText(Btn, 'Close'),
      ),
    );
    await settle(tester);
    expect(find.byType(Field), findsOneWidget);
    expect(posts(fixture, 'wo-paused'), isEmpty);
    await tester.tap(find.byType(BackLink));
    await settle(tester);
    expect(find.byType(WorkItemScreen), findsNothing);
    expect(find.byType(TabBarBottom), findsOneWidget);
  });

  testWidgets('a two-choice question shows both under its sentence, and one '
      'answers it through the factory', (tester) async {
    final fixture = await pump(tester, place: Place.work());
    await tester.ensureVisible(find.widgetWithText(Btn, 'Keep the shim'));
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Keep the shim'));
    await settle(tester);
    expect(posts(fixture, 'wo-shim'), hasLength(1));
    expect(posts(fixture, 'wo-shim').single, contains('Keep the shim'));
  });

  testWidgets('a link to a work item opens its page, with a way back to Work', (
    tester,
  ) async {
    await pump(
      tester,
      place: Place.work(host: 'local', id: 'wo-rebase'),
    );
    expect(find.byType(WorkItemScreen), findsOneWidget);
    expect(find.byType(TabBarBottom), findsNothing);
    await tester.tap(find.byType(BackLink));
    await settle(tester);
    expect(find.byType(WorkItemScreen), findsNothing);
    expect(find.byType(TabBarBottom), findsOneWidget);
  });

  testWidgets('a worker\'s page has one way back', (tester) async {
    for (final parked in [false, true]) {
      await pump(
        tester,
        place: const Place(PlaceKind.thread, host: 'local', id: 'ag-w'),
        items: [workerItem(parked: parked)],
        threadStore: emptyThread,
        parkedTranscriptFor: loadingTranscript,
      );
      await settle(tester);

      expect(find.byType(BackLink), findsNothing);
      expect(find.byTooltip('Back'), findsOneWidget);
    }
  });

  testWidgets('Back from a worker returns to the page it was opened from', (
    tester,
  ) async {
    await pump(
      tester,
      place: Place.work(),
      items: [workerItem()],
      statuses: {'wo-worker': status('wo-worker', waitingOn: 'worker')},
      threadStore: emptyThread,
      parkedTranscriptFor: loadingTranscript,
    );
    await settle(tester);
    await tester.ensureVisible(find.text('Follow the worker'));
    await tester.pump();
    await tester.tap(find.text('Follow the worker'));
    await settle(tester);
    expect(find.byType(WorkItemScreen), findsOneWidget);
    await tester.tap(find.text('The implementer'));
    await settle(tester);
    expect(find.byType(WorkerPage), findsOneWidget);

    await tester.tap(find.byTooltip('Back'));
    await settle(tester);
    expect(find.byType(WorkerPage), findsNothing);
    expect(find.byType(WorkItemScreen), findsOneWidget);

    await pump(
      tester,
      place: const Place(PlaceKind.thread, host: 'local', id: 'ag-w'),
      items: [workerItem()],
      threadStore: emptyThread,
      parkedTranscriptFor: loadingTranscript,
    );
    await settle(tester);
    expect(find.byType(WorkerPage), findsOneWidget);
    await tester.tap(find.byTooltip('Back'));
    await settle(tester);
    expect(find.byType(WorkerPage), findsNothing);
    expect(find.byType(TabBarBottom), findsOneWidget);
  });

  testWidgets('a conversation\'s bar leaves room for its title', (
    tester,
  ) async {
    final now = DateTime.utc(2026, 11, 17, 12);
    final inference = inferenceFixture(
      now,
      plans: inferencePlans(now, week: .93),
    );
    addTearDown(inference.dispose);
    await pump(
      tester,
      place: const Place(PlaceKind.thread, host: 'local', id: 'ag-w'),
      items: [workerItem(parked: true)],
      inference: inference,
      parkedTranscriptFor: loadingTranscript,
    );
    await settle(tester);

    expect(find.byTooltip('Search'), findsNothing);
    expect(find.byTooltip('New'), findsNothing);
    final title = find.text('The implementer · Follow the worker');
    expect(title, findsOneWidget);
    expect(tester.getSize(title).width, greaterThanOrEqualTo(390 / 2));
  });

  testWidgets('a wide window keeps the row with the item\'s name', (
    tester,
  ) async {
    await pump(
      tester,
      width: 1280,
      place: const Place(PlaceKind.thread, host: 'local', id: 'ag-w'),
      items: [workerItem(parked: true)],
      parkedTranscriptFor: loadingTranscript,
    );
    await settle(tester);

    expect(find.byType(BackLink), findsOneWidget);
  });

  testWidgets('a link to an item that is gone keeps the tab bar', (
    tester,
  ) async {
    await pump(
      tester,
      place: Place.work(host: 'local', id: 'wo-gone'),
    );
    expect(
      find.text('That work item is no longer on this host'),
      findsOneWidget,
    );
    expect(find.byType(TabBarBottom), findsOneWidget);
  });
}

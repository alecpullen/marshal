import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/dag_model.dart' show FloorDag;
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart' show ThreadStatus;
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_list.dart';
import 'package:marshal_app/src/ui/now/now_phone.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';
import '../../support/floor_list.dart' show factoryStatusOf;
import '../../support/outline.dart';
import '../../support/kit.dart' show hover;
import '../../support/screens.dart' show shellNow;
import '../../support/studio_app.dart';

/// The Now list (Studio redesign D8, D9): the groups in D9's order, a row
/// selected into `/now/<host>/<id>`, *Done today* collapsed by default,
/// `?show=needs` collapsing the others, and the empty state saying *Nothing needs you*.
void main() {
  inbox.Ask ask(String id, String title, {List<inbox.AskAction>? actions}) =>
      inbox.Ask(
        host: 'strix',
        id: id,
        kind: inbox.AskKind.approval,
        thread: null,
        title: title,
        body: '',
        actions:
            actions ??
            const [
              inbox.AskAction('Approve once', primary: true),
              inbox.AskAction('Deny'),
            ],
        since: shellNow.subtract(const Duration(minutes: 12)),
        source: AskSource.fleet,
        scope: AskScope.everyone,
      );

  NowEntry entry(
    NowGroupKind kind,
    String title, {
    String host = 'strix',
    String sentence = 'The bridge sentence',
    String? where,
    DateTime? since,
    inbox.Ask? ask,
    int? stage,
    String? round,
    bool blocking = false,
    FloorOrderSummary? order,
  }) => NowEntry(
    host: host,
    id: title,
    kind: kind,
    title: title,
    sentence: sentence,
    where: where,
    since: since ?? shellNow.subtract(const Duration(minutes: 12)),
    ask: ask,
    stage: stage,
    round: round,
    blocking: blocking,
    order: order,
  );

  Future<void> pump(
    WidgetTester tester,
    NowList list, {
    double width = 900,
  }) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: NowList(
          groups: list.groups,
          now: list.now,
          selectedHost: list.selectedHost,
          selectedId: list.selectedId,
          showNeeds: list.showNeeds,
          empty: list.empty,
          staleAge: list.staleAge,
          onSelect: list.onSelect,
          actionsFor: list.actionsFor,
          outlines: list.outlines,
          statuses: list.statuses,
        ),
      ),
    );
    await tester.pump();
  }

  testWidgets('draws the groups in order', (tester) async {
    final groups = [
      NowGroup(NowGroupKind.needsYou, [
        entry(
          NowGroupKind.needsYou,
          'A question',
          ask: ask('tc-1', 'A question'),
        ),
      ]),
      NowGroup(NowGroupKind.stopped, [
        entry(NowGroupKind.stopped, 'A stopped item'),
      ]),
      NowGroup(NowGroupKind.running, [
        entry(NowGroupKind.running, 'A running item'),
      ]),
      NowGroup(NowGroupKind.ready, [entry(NowGroupKind.ready, 'A ready item')]),
      NowGroup(NowGroupKind.doneToday, [
        entry(NowGroupKind.doneToday, 'A done item'),
      ]),
    ];
    await pump(tester, NowList(groups: groups, now: shellNow));

    final labels = [
      'Needs you',
      'Stopped',
      'Running',
      'Ready to merge',
      'Done today · 1',
    ];
    final ys = [
      for (final label in labels) tester.getTopLeft(find.text(label)).dy,
    ];
    expect(ys, orderedEquals([...ys]..sort()));
  });

  testWidgets('selecting a row changes the URL', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final calls = <MethodCall>[];
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      calls.add(call);
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.navigation, null),
    );

    final started = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          agents: [
            agent(
              id: 'a-1',
              pending: const PendingRequest(
                kind: PendingKind.pendingApproval,
                id: 'tc-1',
                params: {'command': 'git push'},
              ),
            ),
          ],
        ),
      ], now: shellNow),
    );
    final fixture = started!;
    await tester.runAsync(() => fixture.refresh());
    final box = inbox.InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(box.dispose);

    await tester.pumpWidget(
      studioRouted(
        services: fakeServices(store: fixture.store, inbox: box),
        initialPlace: const Place.now(),
      ),
    );
    for (var i = 0; i < 6; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    calls.clear();

    await tester.tap(find.text('git push'));
    await tester.pump();

    final written = calls
        .where((call) => call.method == 'routeInformationUpdated')
        .toList();
    expect(written, hasLength(1), reason: '$calls');
    final arguments = written.single.arguments! as Map<Object?, Object?>;
    expect(arguments['uri'], '/now/local/tc-1');
  });

  testWidgets('Done today starts collapsed', (tester) async {
    final groups = [
      NowGroup(NowGroupKind.doneToday, [
        entry(NowGroupKind.doneToday, 'A merged item'),
      ]),
    ];
    await pump(tester, NowList(groups: groups, now: shellNow));

    expect(find.text('Done today · 1'), findsOneWidget);
    expect(find.text('A merged item'), findsNothing);

    await tester.tap(find.text('Done today · 1'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    expect(find.text('Done today'), findsOneWidget);
    expect(find.text('A merged item'), findsOneWidget);
  });

  testWidgets('show=needs collapses the others', (tester) async {
    final groups = [
      NowGroup(NowGroupKind.needsYou, [
        entry(
          NowGroupKind.needsYou,
          'A question',
          ask: ask('tc-1', 'A question'),
        ),
      ]),
      NowGroup(NowGroupKind.running, [
        entry(NowGroupKind.running, 'A running item'),
      ]),
      NowGroup(NowGroupKind.ready, [entry(NowGroupKind.ready, 'A ready item')]),
    ];
    await pump(tester, NowList(groups: groups, now: shellNow, showNeeds: true));

    expect(find.text('A question'), findsOneWidget);
    expect(find.text('A running item'), findsNothing);
    expect(find.text('A ready item'), findsNothing);
    expect(find.text('Running'), findsOneWidget);
    expect(find.text('Ready to merge'), findsOneWidget);
  });

  testWidgets('an empty Now says nothing needs you', (tester) async {
    await pump(tester, NowList(groups: const [], now: shellNow));

    expect(find.text('Nothing needs you'), findsOneWidget);
    final message = tester.widget<StateMessage>(find.byType(StateMessage));
    expect(message.kind, StateKind.empty);
  });

  testWidgets('an entry with no time has no tooltip on its age', (
    tester,
  ) async {
    const noTime = NowEntry(
      host: 'strix',
      id: 'no-time',
      kind: NowGroupKind.running,
      title: 'A running item with no time',
      sentence: 'Running',
    );
    await pump(
      tester,
      NowList(
        groups: const [
          NowGroup(NowGroupKind.running, [noTime]),
        ],
        now: shellNow,
      ),
    );
    final row = tester.widget<WorkRow>(find.byType(WorkRow));
    expect(row.age, '');
    expect(row.ageTip, isNull);
    final ageText = find.descendant(
      of: find.byType(WorkRow),
      matching: find.byWidgetPredicate((w) => w is Text && w.data == ''),
    );
    expect(
      find.ancestor(of: ageText, matching: find.byType(Tip)),
      findsNothing,
    );
  });

  testWidgets('the empty state keeps running work below it', (tester) async {
    final groups = [
      NowGroup(NowGroupKind.running, [
        entry(NowGroupKind.running, 'A running item'),
      ]),
    ];
    await pump(tester, NowList(groups: groups, now: shellNow));

    expect(find.text('Nothing needs you'), findsOneWidget);
    expect(find.text('A running item'), findsOneWidget);
  });

  testWidgets('NowPlace shows its loading state', (tester) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: NowPlace(
          asks: const [],
          orders: const [],
          statuses: const {},
          now: shellNow,
          state: StateKind.loading,
        ),
      ),
    );
    expect(find.byType(StateMessage), findsOneWidget);
  });

  group('the outline', () {
    FloorOrderSummary orderFor(FactoryItem item) => FloorOrderSummary(
      host: 'strix',
      item: item,
      code: '',
      projectName: 'alpha',
      stage: Stage.implement,
      status: ThreadStatus.running,
      doneSteps: 0,
      totalSteps: 0,
      progressLabel: '',
      summaryLabel: '',
      summaryStatus: ThreadStatus.running,
      dag: const FloorDag(nodes: [], edges: [], defaultSelectedId: null),
    );

    testWidgets("a work item's row on Now has an outline", (tester) async {
      final item = factoryItem(
        id: 'wo-now',
        title: 'A work item on Now',
        state: 'implementing',
        effects: [
          factoryEffect(
            'implement',
            poolModel: 'openscale.so/deepseek-v4.1-flash',
          ),
        ],
      );
      final order = orderFor(item);
      final factory = OutlineTestFactory({('strix', item.id): item})
        ..onRead = (host, id) async => outlineOverview(itemID: id);
      addTearDown(factory.dispose);
      final reader = outlineReader(factory);
      addTearDown(reader.dispose);
      final groups = [
        NowGroup(NowGroupKind.running, [
          entry(NowGroupKind.running, 'A work item on Now', order: order),
        ]),
      ];
      await pump(
        tester,
        NowList(groups: groups, now: shellNow, outlines: reader),
        width: 1440,
      );
      await hover(tester, find.text('A work item on Now'));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();
      expect(find.text('Builder'), findsOneWidget);
      expect(find.text('Reviewer'), findsOneWidget);
      expect(find.text('deepseek-v4.1-flash'), findsOneWidget);
    });

    testWidgets('the outline names what it holds up and, on several hosts, '
        'where it runs', (tester) async {
      final item = factoryItem(
        id: 'wo-now',
        title: 'A work item on Now',
        state: 'implementing',
        effects: [
          factoryEffect(
            'implement',
            poolModel: 'openscale.so/deepseek-v4.1-flash',
          ),
        ],
      );
      final order = orderFor(item);
      final factory = OutlineTestFactory({('strix', item.id): item})
        ..onRead = (host, id) async => outlineOverview(itemID: id);
      addTearDown(factory.dispose);
      final reader = outlineReader(factory);
      addTearDown(reader.dispose);
      final groups = [
        NowGroup(NowGroupKind.running, [
          entry(NowGroupKind.running, 'A work item on Now', order: order),
          entry(NowGroupKind.running, 'Another host’s row', host: 'other'),
        ]),
      ];
      final statuses = {
        ('strix', item.id): factoryStatusOf(item.id, blockedQueuedCount: 2),
      };
      await pump(
        tester,
        NowList(
          groups: groups,
          now: shellNow,
          outlines: reader,
          statuses: statuses,
        ),
        width: 1440,
      );
      await hover(tester, find.text('A work item on Now'));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();
      expect(find.text('Holds up'), findsOneWidget);
      expect(find.text('2 queued items'), findsOneWidget);
      expect(find.text('Runs on'), findsOneWidget);
      expect(find.text('strix'), findsOneWidget);
    });

    testWidgets('the row whose item is open has no outline', (tester) async {
      final item = factoryItem(
        id: 'wo-now',
        title: 'A work item on Now',
        state: 'implementing',
        effects: [
          factoryEffect(
            'implement',
            poolModel: 'openscale.so/deepseek-v4.1-flash',
          ),
        ],
      );
      final order = orderFor(item);
      final factory = OutlineTestFactory({('strix', item.id): item})
        ..onRead = (host, id) async => outlineOverview(itemID: id);
      addTearDown(factory.dispose);
      final reader = outlineReader(factory);
      addTearDown(reader.dispose);
      final groups = [
        NowGroup(NowGroupKind.running, [
          entry(NowGroupKind.running, 'A work item on Now', order: order),
        ]),
      ];
      await pump(
        tester,
        NowList(
          groups: groups,
          now: shellNow,
          selectedHost: 'strix',
          selectedId: 'A work item on Now',
          outlines: reader,
        ),
        width: 1440,
      );
      await hover(tester, find.text('A work item on Now'));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();
      expect(find.text('Builder'), findsNothing);
    });

    testWidgets('holding a row on a phone shows the outline', (tester) async {
      final item = factoryItem(
        id: 'wo-now',
        title: 'A work item on Now',
        state: 'implementing',
        effects: [
          factoryEffect(
            'implement',
            poolModel: 'openscale.so/deepseek-v4.1-flash',
          ),
        ],
      );
      final order = orderFor(item);
      final factory = OutlineTestFactory({('strix', item.id): item})
        ..onRead = (host, id) async => outlineOverview(itemID: id);
      addTearDown(factory.dispose);
      final reader = outlineReader(factory);
      addTearDown(reader.dispose);
      final groups = [
        NowGroup(NowGroupKind.running, [
          entry(NowGroupKind.running, 'A work item on Now', order: order),
          entry(NowGroupKind.running, 'Another host’s row', host: 'other'),
        ]),
      ];
      tester.view.physicalSize = const Size(390, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: NowPhoneList(
            groups: groups,
            now: shellNow,
            actionsFor: (context, entry) => const [],
            allActionsFor: (context, entry) => const [],
            hosts: const ['other', 'strix'],
            projects: const [],
            onHost: (_) {},
            onProject: (_) {},
            outlines: reader,
            statuses: {
              ('strix', item.id): factoryStatusOf(
                item.id,
                blockedQueuedCount: 1,
              ),
            },
          ),
        ),
      );
      await tester.pump();
      await tester.longPress(find.text('A work item on Now'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.text('Builder'), findsOneWidget);
      expect(find.text('Holds up'), findsOneWidget);
      expect(find.text('1 queued item'), findsOneWidget);
      expect(find.text('Runs on'), findsOneWidget);
    });

    testWidgets('a row about something else has none', (tester) async {
      final groups = [
        NowGroup(NowGroupKind.stopped, [
          entry(NowGroupKind.stopped, 'A stopped item'),
        ]),
      ];
      await pump(tester, NowList(groups: groups, now: shellNow), width: 1440);
      await hover(tester, find.text('A stopped item'));
      await tester.pump(const Duration(milliseconds: 600));
      expect(find.text('Builder'), findsNothing);
    });
  });

  group('motion', () {
    NowGroup running(List<String> titles) => NowGroup(NowGroupKind.running, [
      for (final title in titles) entry(NowGroupKind.running, title),
    ]);
    double top(WidgetTester tester, String title) =>
        tester.getTopLeft(find.text(title)).dy;

    testWidgets('nothing moves on first load', (tester) async {
      await pump(
        tester,
        NowList(
          groups: [
            running(['One', 'Two']),
          ],
          now: shellNow,
        ),
      );
      final at = top(tester, 'Two');
      await tester.pump(Motion.base);
      expect(top(tester, 'Two'), at);
      expect(find.text('One'), findsOneWidget);
    });

    testWidgets('an answered row closes up and the next slides to it', (
      tester,
    ) async {
      await pump(
        tester,
        NowList(
          groups: [
            running(['One', 'Two']),
          ],
          now: shellNow,
        ),
      );
      final first = top(tester, 'One');
      final second = top(tester, 'Two');
      await pump(
        tester,
        NowList(
          groups: [
            running(['Two']),
          ],
          now: shellNow,
        ),
      );
      await tester.pump(Motion.base ~/ 2);
      expect(top(tester, 'Two'), inExclusiveRange(first, second));
      await tester.pump(Motion.base);
      await tester.pump();
      expect(find.text('One'), findsNothing);
      expect(top(tester, 'Two'), first);
    });

    testWidgets('stale data is redrawn at once', (tester) async {
      await pump(
        tester,
        NowList(
          groups: [
            running(['One', 'Two']),
          ],
          now: shellNow,
        ),
      );
      await pump(
        tester,
        NowList(
          groups: [
            running(['Two']),
          ],
          now: shellNow,
          staleAge: '4m',
        ),
      );
      expect(find.text('One'), findsNothing);
    });
  });
}

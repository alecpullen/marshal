import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_list.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';
import '../../support/screens.dart' show shellNow;
import '../../support/studio_app.dart';

/// The Now list (Studio redesign D8, D9): the groups in D9's order, a row
/// selected into `/now/<host>/<id>`, *Done today* collapsed by default,
/// `?show=needs` collapsing the others, a two-choice ask answered inline,
/// and the empty state saying *Nothing needs you*.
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
    String sentence = 'The bridge sentence',
    String? where,
    DateTime? since,
    inbox.Ask? ask,
    int? stage,
    String? round,
    bool blocking = false,
  }) => NowEntry(
    host: 'strix',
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
          spendToday: list.spendToday,
          onSelect: list.onSelect,
          onAnswer: list.onAnswer,
          onNewWork: list.onNewWork,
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

  testWidgets('a two-choice ask answers inline', (tester) async {
    final answered = <String>[];
    final question = ask('tc-1', 'git push');
    final groups = [
      NowGroup(NowGroupKind.needsYou, [
        entry(NowGroupKind.needsYou, 'git push', ask: question),
      ]),
    ];
    await pump(
      tester,
      NowList(
        groups: groups,
        now: shellNow,
        onAnswer: (ask, action, {reply, answers}) {
          answered.add('${ask.id}:${action.label}');
        },
      ),
    );

    expect(find.text('Approve once'), findsOneWidget);
    expect(find.text('Deny'), findsOneWidget);
    await tester.tap(find.text('Approve once'));
    await tester.pump();

    expect(answered, ['tc-1:Approve once']);
  });

  testWidgets('a stopped row shows its retry actions', (tester) async {
    final stopped = entry(
      NowGroupKind.stopped,
      'Restack after the rebase',
      ask: ask(
        'wo-rebase:recovery',
        'Restack after the rebase',
        actions: const [
          inbox.AskAction('Retry as is', primary: true),
          inbox.AskAction('Retry on new base'),
        ],
      ),
    );
    final groups = [
      NowGroup(NowGroupKind.stopped, [stopped]),
    ];
    await pump(tester, NowList(groups: groups, now: shellNow));

    expect(find.text('Retry as is'), findsOneWidget);
    expect(find.text('Retry on new base'), findsOneWidget);
  });

  testWidgets('an empty Now says nothing needs you', (tester) async {
    await pump(tester, NowList(groups: const [], now: shellNow));

    expect(find.text('Nothing needs you'), findsOneWidget);
    final message = tester.widget<StateMessage>(find.byType(StateMessage));
    expect(message.kind, StateKind.empty);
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
}

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/pulls_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/pulls/fix_control.dart';
import 'package:marshal_app/src/ui/pulls/pull_facts.dart';
import 'package:marshal_app/src/ui/pulls/send_back_control.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/kit.dart';

/// The Merge control (F5 decision 13) after review: an agent's pull request
/// merges through the agent's own route, and a factory item's is not offered
/// at all — the factory's command names the pull request's reviewed node id,
/// which a pull record does not carry, so the only request the app could make
/// is one the bridge answers 400.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  contract.PullRecord record({bool factory = false}) => contract.PullRecord(
    id: 'acme/widgets#131',
    repoID: 'acme/widgets',
    projectRoot: '/home/u/marshal',
    number: 131,
    url: 'https://forge.example/acme/widgets/pull/131',
    title: 'Quiet capture mode',
    headRef: 'factory/ci-first-review',
    baseRef: 'main',
    headSHA: 'a1b2c3d4',
    draft: false,
    additions: 412,
    deletions: 96,
    origin: factory
        ? contract.PullOrigin.pullOriginFactory
        : contract.PullOrigin.pullOriginAgent,
    agentID: factory ? null : 'a-1',
    factoryItem: factory ? 'item-7' : null,
    state: contract.PullState.pullReady,
    checks: const [
      contract.PullCheck(name: 'build', state: contract.CheckState.checkPassed),
      contract.PullCheck(name: 'unit', state: contract.CheckState.checkPassed),
    ],
    reviews: '2 reviews passed',
    observedAt: 1000,
    updatedAt: 1000,
  );

  /// A model over one host serving [pull], and the client it posts through.
  Future<(ModelFixture, PullsModel)> modelFor(
    WidgetTester tester,
    contract.PullRecord pull,
  ) async {
    final built = await tester.runAsync(() async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [agent(id: 'a-1', name: 'Quiet capture mode')],
        ),
      ]);
      await fixture.refresh();
      fixture.serve('local', '/api/pulls', {
        'pulls': [pull.toJson()],
      });
      final store = PullsStore(fixture.registry, fixture.store);
      addTearDown(store.dispose);
      await eventually(() => store.all().isNotEmpty);
      final model = PullsModel(store, client: fixture.clientFor);
      addTearDown(model.dispose);
      await eventually(() => model.views.isNotEmpty);
      return (fixture, model);
    });
    return built!;
  }

  /// The card for the single pull request, wired the way a screen wires it.
  Future<void> pumpCard(WidgetTester tester, PullsModel model) async {
    tester.view.physicalSize = const Size(900, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        home: Align(
          alignment: Alignment.topLeft,
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: SizedBox(
              width: 820,
              child: AnimatedBuilder(
                animation: model,
                builder: (context, _) {
                  final pull = model.views.single;
                  return PrCard(
                    pull: pullFactsOf(pull, now: now),
                    actions: pullCardActions(context, pull: pull, model: model),
                  );
                },
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
  }

  testWidgets('a factory item’s merge is disabled, with the reason, and posts '
      'nothing', (tester) async {
    final (fixture, model) = await modelFor(tester, record(factory: true));
    await pumpCard(tester, model);

    final actions = tester.widget<PrCard>(find.byType(PrCard)).actions;
    expect(actions.merge, isNull, reason: 'there is no route to post');
    expect(actions.mergeNote, workItemMergeNote);

    final merge = tester.widget<Btn>(find.widgetWithText(Btn, 'Merge'));
    expect(merge.onTap, isNull, reason: 'drawn disabled, not offered');
    expect(
      hasTip(
        tester,
        find.descendant(
          of: find.widgetWithText(Btn, 'Merge'),
          matching: find.text('Merge'),
        ),
        workItemMergeNote,
      ),
      isTrue,
      reason: 'a disabled merge says which phase brings it',
    );

    // A tap on a disabled control takes no action, and nothing is posted: the
    // request that would have been sent is one the bridge always refuses.
    await tester.tap(find.widgetWithText(Btn, 'Merge'));
    await tester.pump();
    expect(
      fixture.requests('local').where((request) => request.method != 'GET'),
      isEmpty,
      reason: 'no merge is posted for a work item’s pull request',
    );
  });

  testWidgets('an agent’s merge is still offered', (tester) async {
    final (_, model) = await modelFor(tester, record());
    await pumpCard(tester, model);

    final actions = tester.widget<PrCard>(find.byType(PrCard)).actions;
    expect(actions.merge, isNotNull, reason: 'the agent route still posts');
    expect(actions.mergeNote, isNull);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Merge')).onTap,
      isNotNull,
    );
    // What it posts is `pulls_model_test`'s: the agent's own merge route.
  });

  // What a person sees between pressing Merge and the forge's answer: the card
  // says so and cannot merge twice, a refusal is said, and a merge that went
  // through moves the card without waiting for a stream delta that may be late.
  group('after the merge is confirmed', () {
    Future<void> confirm(WidgetTester tester) async {
      await tester.tap(find.widgetWithText(Btn, 'Merge'));
      await tester.pump();
      await tester.tap(
        find.descendant(
          of: find.byType(Sheet),
          matching: find.widgetWithText(Btn, 'Merge'),
        ),
      );
      await tester.pump();
      // The request leaves the process: real time, not the test clock.
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 60)),
      );
      await tester.pump();
    }

    /// Lets the bridge's answers arrive, which take real time, and draws them.
    Future<void> settle(WidgetTester tester) async {
      for (var i = 0; i < 10; i++) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 150)),
        );
        await tester.pump();
      }
    }

    testWidgets('the card says Merging until the bridge answers', (
      tester,
    ) async {
      final (fixture, model) = await modelFor(tester, record());
      fixture.bridges['local']!.reply(
        'POST',
        '/api/agents/a-1/merge',
        const FakeReply(
          200,
          headers: {'content-type': 'application/json'},
          body: '{}',
          delay: Duration(milliseconds: 400),
        ),
      );
      fixture.serve('local', '/api/pulls/acme%2Fwidgets%23131', {
        ...record().toJson(),
        'state': 'in_progress',
      });
      await pumpCard(tester, model);

      await confirm(tester);

      expect(find.widgetWithText(Btn, 'Merging…'), findsOneWidget);
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, 'Merging…')).onTap,
        isNull,
        reason: 'a second press is not a second merge',
      );

      await settle(tester);

      expect(find.widgetWithText(Btn, 'Merging…'), findsNothing);
      expect(
        find.widgetWithText(Btn, 'Merge'),
        findsNothing,
        reason: 'the card was read again and is no longer ready to merge',
      );
    });

    testWidgets('a refused merge is said, and Merge is offered again', (
      tester,
    ) async {
      final (fixture, model) = await modelFor(tester, record());
      fixture.bridges['local']!.reply(
        'POST',
        '/api/agents/a-1/merge',
        const FakeReply(
          409,
          headers: {'content-type': 'application/json'},
          body: '{"error":"the base moved: rebase first"}',
        ),
      );
      await pumpCard(tester, model);

      await confirm(tester);
      await settle(tester);

      expect(find.text('The merge did not go through'), findsOneWidget);
      expect(find.text('the base moved: rebase first'), findsOneWidget);
      expect(find.widgetWithText(Btn, 'Merging…'), findsNothing);
      expect(find.widgetWithText(Btn, 'Merge'), findsWidgets);
    });
  });

  testWidgets('a message the bridge refused is said, not lost', (tester) async {
    final (fixture, model) = await modelFor(tester, record());
    // Whether the agent is running or idle decides the route; both refuse.
    for (final route in ['prompt', 'steer']) {
      fixture.bridges['local']!.reply(
        'POST',
        '/api/sessions/a-1/$route',
        const FakeReply(
          409,
          headers: {'content-type': 'application/json'},
          body: '{"error":"the agent is closed"}',
        ),
      );
    }
    tester.view.physicalSize = const Size(900, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        home: Builder(
          builder: (context) => Btn(
            'Send back',
            onTap: () => sendBackToAgent(
              context,
              pull: model.views.single,
              model: model,
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('Send back'));
    await tester.pump();
    await tester.enterText(find.byType(EditableText), 'Pin the clock');
    await tester.tap(find.widgetWithText(Btn, 'Send it'));
    for (var i = 0; i < 8; i++) {
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 100)),
      );
      await tester.pump();
    }

    expect(find.text('The message did not go through'), findsOneWidget);
    expect(find.text('the agent is closed'), findsOneWidget);
  });
}

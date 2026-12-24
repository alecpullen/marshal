import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/new_work/project_composer.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';
import '../../support/studio_app.dart';

void main() {
  const root = '/home/u/marshal';
  const peerRoot = '/home/u/peer';
  final now = DateTime.utc(2026, 11, 17, 12);

  ModelsConfig models() => const ModelsConfig(
    providers: {
      'local': ProviderView(
        type: 'ollama',
        baseURL: 'http://127.0.0.1:11434',
        toolCalling: true,
        hasKey: false,
        keySource: 'none',
      ),
    },
    models: ModelSlots(default_: 'local/qwen3-8b'),
    overrides: {},
    discovered: {},
    customAgents: [],
    budgets: Budgets(
      dailyUSD: 0,
      perAgentUSD: 0,
      onDailyCap: 'pause',
      onAgentCap: 'pause',
    ),
  );

  /// Two hosts: the peer keeps an agent so the shell draws the page rather
  /// than a fleet-level state while this host is unread.
  Future<ModelFixture> startFixture() async => ModelFixture.start([
    FixtureHost(name: 'local', projects: [project(root)], models: models()),
    FixtureHost(
      name: 'peer',
      projects: [project(peerRoot)],
      agents: [agent(id: 'a-peer', project: peerRoot)],
    ),
  ], now: now);

  Future<void> pumpStartPage(
    WidgetTester tester,
    ModelFixture fixture, {
    String host = 'local',
    String? clientHost,
  }) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      studioRouted(
        brightness: Brightness.light,
        services: fakeServices(
          store: fixture.store,
          newWorkFor: (host, projectRoot) => NewWorkModel.forProject(
            project(projectRoot),
            fixture.clientFor(clientHost ?? host),
            host: host,
            setup: fixture.store.setup(host),
            setupOf: fixture.store.setup,
          ),
        ),
        initialPlace: Place.conversation(host: host, id: root),
      ),
    );
    await tester.pump();
    await tester.pump();
  }

  testWidgets('the start page loads until its host is read', (tester) async {
    final fixture = (await tester.runAsync(startFixture))!;
    await tester.runAsync(() => fixture.store.refresh('peer'));

    await pumpStartPage(tester, fixture);

    expect(find.byType(ProjectComposer), findsNothing);
    expect(
      find.byWidgetPredicate(
        (widget) => widget is StateMessage && widget.kind == StateKind.loading,
      ),
      findsWidgets,
    );
    expect(
      find.text('local did not answer.'),
      findsNothing,
      reason: 'nothing is known of the host yet, which is loading, not silence',
    );

    await tester.runAsync(() => fixture.store.refresh('local'));
    await tester.pump();
    await tester.pump();

    expect(find.byType(ProjectComposer), findsOneWidget);
    expect(find.text('local did not answer.'), findsNothing);
    final send = tester.widget<Btn>(
      find.byWidgetPredicate((w) => w is Btn && w.semanticLabel == 'Send'),
    );
    expect(send.onTap, isNotNull);
  });

  testWidgets('a host the fleet does not list is not trapped loading', (
    tester,
  ) async {
    final fixture = (await tester.runAsync(startFixture))!;
    await tester.runAsync(() => fixture.store.refresh('peer'));

    await pumpStartPage(tester, fixture, host: 'ghost', clientHost: 'local');

    expect(
      find.byType(ProjectComposer),
      findsOneWidget,
      reason: 'nothing will ever read a host the fleet does not list',
    );
    expect(find.text('ghost did not answer.'), findsOneWidget);
  });

  testWidgets(
    'a host forgotten while its page is open is not trapped loading',
    (tester) async {
      final fixture = (await tester.runAsync(startFixture))!;
      await tester.runAsync(() async {
        await fixture.store.refresh('local');
        await fixture.store.refresh('peer');
      });

      await pumpStartPage(tester, fixture);
      expect(find.byType(ProjectComposer), findsOneWidget);

      await tester.runAsync(() async => fixture.registry.forget('local'));
      await tester.pump();
      await tester.pump();

      expect(
        find.byType(ProjectComposer),
        findsOneWidget,
        reason: 'the composer draws and says the host did not answer',
      );
      expect(find.text('local did not answer.'), findsOneWidget);
    },
  );

  testWidgets('a host that failed says so and recovers', (tester) async {
    final fixture = (await tester.runAsync(startFixture))!;
    fixture.fail('local', '/api/models');
    await tester.runAsync(() async {
      await fixture.store.refresh('local');
      await fixture.store.refresh('peer');
    });

    await pumpStartPage(tester, fixture);
    expect(find.byType(ProjectComposer), findsOneWidget);
    expect(find.text('local did not answer.'), findsOneWidget);

    await tester.enterText(find.byType(EditableText).first, 'Fix the redirect');
    await tester.pump();
    expect(find.text('Fix the redirect'), findsOneWidget);

    fixture.serve('local', '/api/models', models());
    await tester.runAsync(() => fixture.store.refresh('local'));
    await tester.pump();
    await tester.pump();

    expect(find.text('local did not answer.'), findsNothing);
    expect(
      find.text('Fix the redirect'),
      findsOneWidget,
      reason: 'the typed prompt survives the store notification',
    );
  });
}

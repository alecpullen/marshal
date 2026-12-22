import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/floor_list_model.dart'
    show floorFoldedPreference, floorFoldedValue;
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_reference.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/pulls_store.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/route_translation.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';
import 'package:marshal_app/src/ui/marshal/reference_picker.dart';

import '../../model/support.dart';
import '../../support/pulls.dart';
import '../../support/fake_services.dart';
import '../../support/studio_app.dart';

/// *Ask Marshal* opens the conversation on the **item's** host
/// (factory-manager design D10), not on whichever host the sidebar's scope
/// answers with. On a fleet-wide Floor those two are different, and a
/// conversation on the wrong daemon could not read the item — it would be the
/// promise the access gate exists to keep from being made.
///
/// The evidence is the address the navigation writes: the place names its
/// host, so a reload, Back and a second person all land on the same daemon.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  /// Lets the Studio's real round trips run: a pump advances the widget-side
  /// futures and the delay gives the in-process bridge its time.
  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  FactoryItem item() => factoryItem(
    id: 'wo-answer',
    title: 'Restack the capture branch',
    state: 'implementing',
    project: '/home/u/fleet',
  );

  /// The one conversation [host] holds, with nothing said in it yet: the
  /// navigation is what this test is about.
  MarshalModel conversation(String host) => MarshalModel(
    host: host,
    tasks: () async => const CoordinatorTaskList(tasks: []),
    attention: (_) async => throw StateError('nothing reads attention here'),
    create: (_) async => throw StateError('asking creates nothing'),
    watchRoutes: MarshalWatchRoutes(
      home: () async => MarshalHome(
        task: CoordinatorTask(
          id: 'primary',
          sessionID: 'coord-$host',
          title: 'Marshal',
          status: CoordinatorTaskStatus.coordinatorTaskOpen,
          revision: 1,
          projects: const [],
          createdAt: '2026-12-12T12:00:00Z',
          updatedAt: '2026-12-12T12:00:00Z',
        ),
        agent: CoordinatorAgentState.coordinatorAgentRunning,
      ),
      watch: () async => const MarshalWatch(
        commitments: [],
        decisions: [],
        actions: [],
        watching: MarshalWatching(
          paused: false,
          lastCheckAt: '2026-12-12T11:58:00Z',
          quietChecks: 0,
          held: 0,
          updates: [],
        ),
      ),
      answer: (_, _) async => throw StateError('nothing is answered here'),
      setPaused: (_) async => throw StateError('nothing is paused here'),
      drop: (_) async => throw StateError('nothing is dropped here'),
    ),
  );

  /// What the conversation's composer holds.
  String composerText(MarshalModel model) =>
      model.viewFor(MarshalModel.viewKeyForTask('primary')).draft;

  /// The Studio on a two-host fleet with the item on `strix`, and `alpha`
  /// first and live — so "all hosts" resolves the sidebar's scope to a host
  /// that does not hold the item. Every place the shell writes is collected.
  Future<List<String>> pumpStudio(
    WidgetTester tester, {
    List<MarshalModel>? models,
    void Function(MarshalModel model)? prepare,
    String? mcpProjectID = 'p-fleet',
    List<InboxItem> inboxQueue = const [],
    List<PullRecord> pullRecords = const [],
  }) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    // The running dots pulse for ever, so nothing would settle.
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);

    final addresses = <String>[];
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      if (call.method == 'routeInformationUpdated') {
        final arguments = call.arguments as Map;
        final uri = arguments['uri'];
        if (uri is String) addresses.add(uri);
      }
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.navigation, null),
    );

    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        // The fleet lists one agent, so a non-Floor place draws its content
        // (under the stale banner while no host stream is live) rather than
        // the unavailable state that replaces it.
        FixtureHost(
          name: 'alpha',
          projects: [project('/home/u/alpha')],
          agents: [agent(id: 'a-1', project: '/home/u/alpha')],
        ),
        FixtureHost(
          name: 'strix',
          projects: [
            project(
              '/home/u/fleet',
              mcpProjectID: mcpProjectID,
              repoID: 'repo-1',
            ),
          ],
          factoryItems: [item()],
          queue: inboxQueue,
        ),
      ], now: now),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('strix'));
    PullsModel? pulls;
    if (pullRecords.isNotEmpty) {
      fixture.serve('strix', '/api/pulls', {
        'pulls': [for (final record in pullRecords) record.toJson()],
      });
      final store = PullsStore(fixture.registry, fixture.store);
      addTearDown(store.dispose);
      await tester.runAsync(() => store.refresh('strix'));
      pulls = PullsModel(store, client: fixture.clientFor);
      addTearDown(pulls.dispose);
    }
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'strix',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(inbox.dispose);

    await tester.pumpWidget(
      studioRouted(
        brightness: Brightness.light,
        services: fakeServices(
          store: fixture.store,
          inbox: inbox,
          pulls: pulls,
          factory: factory,
          queueFor: (_) => queue,
          readPreference: (key) => switch (key) {
            floorFoldedPreference => floorFoldedValue(const {
              'rack': false,
              'rack:parked': false,
            }),
            // Pinned, so the item is the panel this test reads
            // (floor-attention D6).
            floorPinnedPreference => 'true',
            _ => null,
          },
          threadStore: (thread) => StackStore.seeded(
            StackSnapshot(
              sessionID: thread.id,
              rev: 0,
              roots: const [],
              nodes: const [],
            ),
          ),
          // The destination exists, which is what offers the action; the
          // conversation itself is never read by this test.
          marshalFor: (host) {
            final made = conversation(host);
            models?.add(made);
            prepare?.call(made);
            return made;
          },
          composerFor: (thread, view) => ComposerModel.fixture(view: view),
          // The session may read the item's project, so the action is offered.
          canAskMarshal: (host, root) async => true,
        ),
        initialPlace: const Place.floor(),
        // An address, so the navigation writes the place it opens.
        startPage: const StartPlace(Place.floor()),
      ),
    );
    await settle(tester);
    return addresses;
  }

  testWidgets('ask marshal opens Marshal on the item\'s host', (tester) async {
    final addresses = await pumpStudio(tester);

    final panel = find.byType(FloorItemView);
    expect(panel, findsOneWidget);
    final action = find.descendant(
      of: panel,
      matching: find.text(askMarshalLabel),
    );
    expect(action, findsOneWidget, reason: 'the action was not offered at all');

    await tester.tap(action);
    await settle(tester);

    expect(addresses, isNotEmpty);
    final place = parsePlace(addresses.last);
    expect(place.kind, PlaceKind.marshal, reason: addresses.last);
    // The item is on strix; alpha is first and live. The conversation must be
    // the one that can read the item, so the place must name strix — not the
    // scope's host.
    expect(place.host, 'strix', reason: addresses.last);
    expect(place.id, isNull, reason: 'the host has one conversation');
    expect(place.draft, isNull, reason: 'asking starts no second one');
    expect(
      place.host,
      isNot('alpha'),
      reason: 'the conversation opened on the sidebar scope, not the item host',
    );
  });

  testWidgets('ask marshal attaches the item reference and previews it once', (
    tester,
  ) async {
    final models = <MarshalModel>[];
    final addresses = await pumpStudio(tester, models: models);
    await tester.tap(
      find.descendant(
        of: find.byType(FloorItemView),
        matching: find.text(askMarshalLabel),
      ),
    );
    await settle(tester);

    expect(models, isNotEmpty, reason: 'addresses: $addresses');
    final model = models.last;
    final reference = model.references.single;
    expect(reference.kind, MarshalReferenceKind.item);
    expect(reference.host, 'strix');
    // The canonical project id, never the project root path.
    expect(reference.projectId, 'p-fleet');
    expect(reference.projectId, isNot('/home/u/fleet'));
    expect(reference.resourceId, 'wo-answer');
    expect(reference.name, 'Restack the capture branch');
    // The verified source link opens the Floor item, never a guessed URL.
    expect(reference.source?.floorItem?.id, 'wo-answer');

    final text = composerText(model);
    expect(text, contains('About *Restack the capture branch*'));
    final block = model.referencePreview;
    expect(block, contains('id=wo-answer'));
    expect(block, contains('host=strix'));
    expect(block, contains('project=p-fleet'));
    expect('id=wo-answer'.allMatches(block).length, 1);
    expect(block, isNot(contains('/floor?item=')));
  });

  testWidgets('ask marshal refuses the attach without a canonical project id', (
    tester,
  ) async {
    final models = <MarshalModel>[];
    final addresses = await pumpStudio(
      tester,
      models: models,
      mcpProjectID: null,
    );
    await tester.tap(
      find.descendant(
        of: find.byType(FloorItemView),
        matching: find.text(askMarshalLabel),
      ),
    );
    await settle(tester);

    expect(models, isNotEmpty, reason: 'addresses: $addresses');
    final model = models.last;
    expect(
      model.references,
      isEmpty,
      reason: 'a project root path is never a canonical project id',
    );
    final text = composerText(model);
    expect(text, contains('About *Restack the capture branch*'));
  });

  testWidgets('asking keeps what was already written and adds its reference', (
    tester,
  ) async {
    final models = <MarshalModel>[];
    await pumpStudio(
      tester,
      models: models,
      prepare: (model) =>
          model.viewFor(MarshalModel.viewKeyForTask('primary')).draft =
              'Before the release, ',
    );
    await tester.tap(
      find.descendant(
        of: find.byType(FloorItemView),
        matching: find.text(askMarshalLabel),
      ),
    );
    await settle(tester);

    final model = models.last;
    expect(composerText(model), 'Before the release, ');
    expect(model.references.single.resourceId, 'wo-answer');
  });

  testWidgets(
    'the picker offers the pending submission and the pull request check',
    (tester) async {
      final models = <MarshalModel>[];
      final addresses = await pumpStudio(
        tester,
        models: models,
        inboxQueue: [
          InboxItem(
            kind: InboxItemKind.inboxItemIntake,
            submission: PendingSubmission(
              id: 'sub-1',
              repoID: 'repo-1',
              title: 'Ship the capture fix',
              clientID: 'c-1',
              createdAt: '2026-12-12T11:00:00Z',
              expiresAt: '2026-12-12T13:00:00Z',
              mode: 'plan',
              origin: 'mcp',
              plan: '## Task 1\n',
              prompt: 'Ship it',
              ref: 'refs/heads/main',
            ),
            at: '2026-12-12T11:00:00Z',
          ),
        ],
        pullRecords: [
          pullView(
            number: 12,
            title: 'Quiet capture mode',
            projectRoot: '/home/u/fleet',
            checks: const [PullCheckView('unit', PullCheckState.failed)],
          ).record,
        ],
      );
      await tester.tap(
        find.descendant(
          of: find.byType(FloorItemView),
          matching: find.text(askMarshalLabel),
        ),
      );
      await settle(tester);

      expect(models, isNotEmpty, reason: 'addresses: $addresses');
      final model = models.last;
      final place = parsePlace(addresses.last);
      expect(place.host, 'strix');
      expect(model.references.single.kind, MarshalReferenceKind.item);

      await tester.tap(find.text('Attach a reference'));
      await tester.pumpAndSettle();
      final picker = find.byType(ReferencePicker);
      expect(
        find.descendant(
          of: picker,
          matching: find.text('Ship the capture fix'),
        ),
        findsOneWidget,
        reason: 'the host’s pending intake submission is offered',
      );
      expect(
        find.descendant(of: picker, matching: find.text('#12 unit')),
        findsOneWidget,
        reason: 'the pull request’s check is offered',
      );

      await tester.tap(
        find.descendant(
          of: picker,
          matching: find.text('Ship the capture fix'),
        ),
      );
      await tester.pumpAndSettle();
      expect(
        model.references.map((reference) => reference.kind),
        contains(MarshalReferenceKind.submission),
      );
      expect(model.referencePreview, contains('host=strix'));
      expect(model.referencePreview, contains('project=p-fleet'));
      expect(model.referencePreview, contains('id=sub-1'));

      await tester.tap(find.text('Attach a reference'));
      await tester.pumpAndSettle();
      await tester.tap(
        find.descendant(
          of: find.byType(ReferencePicker),
          matching: find.text('#12 unit'),
        ),
      );
      await tester.pumpAndSettle();
      expect(
        model.references.map((reference) => reference.kind),
        contains(MarshalReferenceKind.check),
      );
      expect(model.referencePreview, contains('id=acme/widgets#12/unit'));
      expect(model.referencePreview, contains('"#12 unit"'));
    },
  );

  testWidgets(
    'a check name with a link or a credential is made safe in the id',
    (tester) async {
      final models = <MarshalModel>[];
      final addresses = await pumpStudio(
        tester,
        models: models,
        pullRecords: [
          pullView(
            number: 12,
            title: 'Quiet capture mode',
            projectRoot: '/home/u/fleet',
            checks: const [
              PullCheckView(
                'unit https://ci.example/log?token=abc',
                PullCheckState.failed,
              ),
              PullCheckView('token=hunter2', PullCheckState.failed),
            ],
          ).record,
        ],
      );
      await tester.tap(
        find.descendant(
          of: find.byType(FloorItemView),
          matching: find.text(askMarshalLabel),
        ),
      );
      await settle(tester);

      expect(models, isNotEmpty, reason: 'addresses: $addresses');
      final model = models.last;

      await tester.tap(find.text('Attach a reference'));
      await tester.pumpAndSettle();
      final picker = find.byType(ReferencePicker);
      expect(
        find.descendant(
          of: picker,
          matching: find.text('#12 unit [link omitted]'),
        ),
        findsOneWidget,
        reason: 'the check is offered with its link omitted',
      );
      expect(
        find.descendant(
          of: picker,
          matching: find.text('#12 [secret omitted]'),
        ),
        findsOneWidget,
        reason: 'the check is offered with its credential omitted',
      );

      await tester.tap(
        find.descendant(
          of: picker,
          matching: find.text('#12 unit [link omitted]'),
        ),
      );
      await tester.pumpAndSettle();
      final block = model.referencePreview;
      expect(block, contains('id="acme/widgets#12/unit [link omitted]"'));
      expect(block, isNot(contains('ci.example')));
      expect(block, isNot(contains('token=abc')));

      await tester.tap(find.text('Attach a reference'));
      await tester.pumpAndSettle();
      await tester.tap(
        find.descendant(
          of: find.byType(ReferencePicker),
          matching: find.text('#12 [secret omitted]'),
        ),
      );
      await tester.pumpAndSettle();
      final both = model.referencePreview;
      expect(both, contains('acme/widgets#12/[secret omitted]'));
      expect(both, isNot(contains('hunter2')));
    },
  );
}

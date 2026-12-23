import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/child_thread_model.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/inspector_state.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/route_translation.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_inspector_models.dart';
import 'package:marshal_app/src/ui/inspector/host.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/thread/child_panel.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';
import '../../support/studio_app.dart';

/// A parent's transcript with two children the roster lists: 7 and 8 are both
/// live, and the band still carries the running cards the older Studio reads.
StackSnapshot _parent() => const StackSnapshot(
  sessionID: 'a-1',
  rev: 4,
  roots: ['turn:9'],
  nodes: [
    WireNode(
      id: 'turn:9',
      kind: 'turn',
      children: ['msg:9', 'tool:7', 'tool:8'],
    ),
    WireNode(
      id: 'msg:9',
      kind: 'message',
      parent: 'turn:9',
      message: WireMessage(role: 'user', content: 'Fan out to the subagents.'),
    ),
    WireNode(
      id: 'tool:7',
      kind: 'tool',
      parent: 'turn:9',
      tool: WireTool(
        name: 'agent.run',
        display: 'Subagent',
        verb: 'ran',
        subagentID: 7,
        calls: [
          WireCall(
            callID: 'c7',
            target: 'the callers scan',
            summaryLine: 'started as subagent 7',
          ),
        ],
      ),
    ),
    WireNode(
      id: 'tool:8',
      kind: 'tool',
      parent: 'turn:9',
      tool: WireTool(
        name: 'agent.run',
        display: 'Subagent',
        verb: 'ran',
        subagentID: 8,
        calls: [
          WireCall(
            callID: 'c8',
            target: 'the docs sweep',
            summaryLine: 'started as subagent 8',
          ),
        ],
      ),
    ),
    WireNode(
      id: 'band',
      kind: 'band',
      band: WireBand(
        done: 0,
        total: 0,
        entities: [
          WireBandEntity(
            ref: 'sub:7',
            label: '#7 Subagent',
            detail: 'Reading the callers',
          ),
          WireBandEntity(
            ref: 'sub:8',
            label: '#8 Subagent',
            detail: 'Sweeping the docs',
          ),
        ],
        children: [
          WireChildSummary(
            id: 7,
            status: 'running',
            label: 'Subagent',
            headline: 'Reading the callers',
            drillable: true,
          ),
          WireChildSummary(
            id: 8,
            status: 'running',
            label: 'Subagent',
            headline: 'Sweeping the docs',
            drillable: true,
          ),
        ],
      ),
    ),
  ],
);

/// A parent's transcript long enough to scroll: the same children, tool rows
/// and band as [_parent], under forty steps the parent's list can scroll
/// through.
StackSnapshot _longParent() {
  final base = _parent();
  return StackSnapshot(
    sessionID: base.sessionID,
    rev: base.rev,
    roots: base.roots,
    nodes: [
      for (final node in base.nodes)
        if (node.id == 'turn:9')
          WireNode(
            id: 'turn:9',
            kind: 'turn',
            children: [
              'msg:9',
              for (var i = 1; i <= 40; i++) 'step:$i',
              'tool:7',
              'tool:8',
            ],
          )
        else
          node,
      for (var i = 1; i <= 40; i++) ...[
        WireNode(
          id: 'step:$i',
          kind: 'step',
          parent: 'turn:9',
          children: ['tool:s$i'],
          step: WireStep(headline: 'Step $i read a file', startedAt: 1000 + i),
        ),
        WireNode(
          id: 'tool:s$i',
          kind: 'tool',
          parent: 'step:$i',
          tool: WireTool(
            name: 'file.read',
            display: 'Read file',
            verb: 'read',
            calls: [
              WireCall(
                callID: 's$i',
                target: 'lib/file_$i.dart',
                summaryLine: '10 lines',
              ),
            ],
          ),
        ),
      ],
    ],
  );
}

/// One child's own transcript, by its id.
StackSnapshot _child(int id) => StackSnapshot(
  sessionID: 'a-1',
  subagentID: id,
  rev: 1,
  roots: const ['step:1'],
  nodes: [
    WireNode(
      id: 'step:1',
      kind: 'step',
      live: true,
      step: WireStep(
        headline: id == 7 ? 'Reading the callers' : 'Sweeping the docs',
        startedAt: 1000,
      ),
    ),
  ],
);

/// Inspecting a child beside its parent (supervision D3): one child at a time
/// beside the conversation, its own steer and stop commands on the child's own
/// routes, expansion to `Place.withSubagent`, and one sheet on a phone.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Future<void> settleIo(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  /// The URI the Studio last wrote as the page's address.
  List<MethodCall> recordNavigation(WidgetTester tester) {
    final calls = <MethodCall>[];
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      calls.add(call);
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.navigation, null),
    );
    return calls;
  }

  String written(List<MethodCall> calls) =>
      calls
              .where((call) => call.method == 'routeInformationUpdated')
              .last
              .arguments['uri']
          as String;

  /// The Studio, opened on a parent's thread: wide enough for the docked
  /// Overview unless [size] says otherwise.
  Future<ModelFixture> pumpStudio(
    WidgetTester tester, {
    Size size = const Size(1440, 900),
    List<MethodCall>? navigation,
    StackSnapshot Function()? parent,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);

    final fixture = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [
            agent(
              id: 'a-1',
              project: '/home/u/marshal',
              name: 'Clean up the fixtures',
              status: AgentState.agentRunning,
              lastActive: now,
            ),
          ],
        ),
      ], now: now),
    );
    final f = fixture!;
    f.bridges['local']!
      ..reply(
        'GET',
        '/api/sessions/a-1/access',
        const FakeReply(
          200,
          body: '{"mode":"act","auto":false,"system":false,"revision":1}',
        ),
      )
      ..reply('POST', '/api/sessions/a-1/steer', const FakeReply(200))
      ..reply('POST', '/api/sessions/a-1/prompt', const FakeReply(200))
      ..reply(
        'POST',
        '/api/sessions/a-1/subagents/7/steer',
        const FakeReply(200, body: '{"requestId":"r","status":"accepted"}'),
      )
      ..reply(
        'POST',
        '/api/sessions/a-1/subagents/7/cancel',
        const FakeReply(200, body: '{"cancelled":true}'),
      )
      ..reply(
        'POST',
        '/api/sessions/a-1/subagents/8/steer',
        const FakeReply(200, body: '{"requestId":"r","status":"accepted"}'),
      )
      ..reply(
        'POST',
        '/api/sessions/a-1/subagents/8/cancel',
        const FakeReply(200, body: '{"cancelled":true}'),
      )
      ..reply(
        'GET',
        '/api/agents/a-1/diff',
        const FakeReply(200, body: '{"files":[],"diff":""}'),
      )
      ..reply('GET', '/api/agents/a-1/gate', const FakeReply(200, body: '{}'))
      ..reply(
        'GET',
        '/api/agents/a-1/commit-draft',
        const FakeReply(200, body: '{"message":""}'),
      )
      ..reply(
        'GET',
        '/api/sessions/a-1/step-diffs',
        const FakeReply(200, body: '{"steps":[]}'),
      )
      ..reply(
        'GET',
        '/api/agents/a-1/review/comments',
        const FakeReply(200, body: '{"comments":[]}'),
      )
      ..reply('GET', '/api/agents/a-1/files', const FakeReply(200, body: '[]'));
    await tester.runAsync(() => f.refresh());

    final inboxModel = inbox.InboxModel(f.store, client: f.clientFor);
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      studioRouted(
        brightness: Brightness.light,
        services: fakeServices(
          store: f.store,
          inbox: inboxModel,
          threadStore: (thread) =>
              StackStore.seeded(parent?.call() ?? _parent()),
          subagentStore: (thread, subagentId) =>
              StackStore.seeded(_child(subagentId)),
          // The child's own commands go through the host's real client, so a
          // test reads the route each one was sent to.
          childThreadFor: (thread, subagentId, parent, child) =>
              ChildThreadModel(
                sessionId: thread.id,
                subagentId: subagentId,
                parent: parent,
                store: child,
                steer: (message, requestId) => f
                    .clientFor(thread.host)
                    .steerSubagent(
                      thread.id,
                      subagentId,
                      SubagentSteerRequest(
                        requestID: requestId,
                        message: message,
                      ),
                    ),
                cancel: () => f
                    .clientFor(thread.host)
                    .cancelSubagent(thread.id, subagentId),
              ),
          composerFor: (thread, view) => ComposerModel.forSession(
            f.clientFor(thread.host),
            thread.id,
            view: view,
          ),
          inspectorFor: (host, thread, subagentId) {
            final models = ThreadInspectorModels(
              f.clientFor(host),
              agentId: thread.id,
              sessionId: thread.id,
              root: thread.project,
              subagentId: subagentId,
            );
            return ThreadInspector(
              state: InspectorState(),
              body: (tab) => inspectorBody(models, tab),
              start: models.start,
              dispose: models.dispose,
            );
          },
        ),
        initialPlace: const Place.floor(),
        // The page's own address, so a place this test opens writes the
        // route the browser and Back read.
        startPage: const StartPlace(
          Place(PlaceKind.thread, host: 'local', id: 'a-1'),
        ),
      ),
    );
    await settleIo(tester);
    return f;
  }

  /// The POSTs the fake client recorded, as their paths.
  List<String> posts(ModelFixture f) => [
    for (final request in f.requests('local'))
      if (request.method == 'POST') request.uri,
  ];

  /// The child's own field, as it draws in the side panel.
  Finder childField() => find.descendant(
    of: find.byType(ChildPanel),
    matching: find.byType(EditableText),
  );

  /// The parent's own transcript list, before any child opens beside it.
  Finder parentList() => find.descendant(
    of: find.byType(Transcript).first,
    matching: find.byType(ListView),
  );

  double parentScroll(WidgetTester tester) =>
      tester.widget<ListView>(parentList().first).controller!.offset;

  /// The parent's own composer field, which names the parent's conversation.
  Finder parentField() => find.descendant(
    of: find.byType(ThreadComposer),
    matching: find.byType(EditableText),
  );

  testWidgets('a roster click opens the child beside the parent', (
    tester,
  ) async {
    await pumpStudio(tester);

    // The roster is docked in the Overview beside the conversation, and the
    // parent's own messages are there too.
    expect(find.text('#7'), findsOneWidget);
    expect(find.text('#8'), findsOneWidget);
    expect(find.textContaining('Fan out to the subagents'), findsOneWidget);

    await tester.tap(find.text('#7'));
    await settleIo(tester);

    // The child is drawn beside the parent, by its ID and assignment, and the
    // parent's conversation is still there with it.
    final panel = find.byType(ChildPanel);
    expect(panel, findsOneWidget);
    expect(
      find.descendant(of: panel, matching: find.text('#7 · the callers scan')),
      findsOneWidget,
    );
    expect(find.textContaining('Fan out to the subagents'), findsOneWidget);
    // Its controls name the same child, and the child's own rows are in it.
    expect(find.text('Steer #7 · the callers scan…'), findsOneWidget);
    expect(find.text('Stop #7 · the callers scan'), findsOneWidget);
    expect(
      find.descendant(of: panel, matching: find.text('Reading the callers')),
      findsOneWidget,
    );
  });

  testWidgets('a second child replaces the first beside the parent', (
    tester,
  ) async {
    await pumpStudio(tester);

    // The roster opens the first child; the parent's own transcript carries
    // the link that started the second, and it stays beside the child.
    await tester.tap(find.text('#7'));
    await settleIo(tester);
    expect(find.byType(ChildPanel), findsOneWidget);

    await tester.tap(find.text('Subagent #8'));
    await settleIo(tester);

    // One child at a time: the second is beside the parent and the first is
    // released with its own store, its model and its view. The bar's search
    // is a field too, so the parent's composer and the child's are the other
    // two.
    expect(find.byType(ChildPanel), findsOneWidget);
    expect(find.text('#8 · the docs sweep'), findsOneWidget);
    expect(find.text('#7 · the callers scan'), findsNothing);
    expect(find.byType(EditableText), findsNWidgets(3));
  });

  testWidgets('steer and stop are sent to the child’s own routes', (
    tester,
  ) async {
    final f = await pumpStudio(tester);

    await tester.tap(find.text('#7'));
    await settleIo(tester);

    await tester.enterText(childField().first, 'check the callers test first');
    await tester.tap(
      find.descendant(of: find.byType(ChildPanel), matching: find.text('Send')),
    );
    await settleIo(tester);

    expect(
      posts(f),
      contains('/api/sessions/a-1/subagents/7/steer'),
      reason: 'the steer is the child’s own command',
    );
    expect(find.text('Queued for the subagent'), findsOneWidget);
    expect(
      posts(f),
      isNot(contains('/api/sessions/a-1/steer')),
      reason: 'the parent’s turn is never steered by a child’s field',
    );

    await tester.tap(find.text('Stop #7 · the callers scan'));
    await settleIo(tester);
    await tester.tap(find.widgetWithText(Btn, 'Stop subagent').last);
    await settleIo(tester);

    expect(posts(f), contains('/api/sessions/a-1/subagents/7/cancel'));
    expect(find.text('Stopping'), findsOneWidget);
  });

  testWidgets('expanding opens the child’s own page, and Back restores the '
      'parent', (tester) async {
    final navigation = recordNavigation(tester);
    await pumpStudio(tester, navigation: navigation);

    // The person is writing to the parent before opening the child.
    await tester.enterText(
      find.descendant(
        of: find.byType(ThreadComposer),
        matching: find.byType(EditableText),
      ),
      'keep this for the parent',
    );
    await tester.pump();
    expect(find.text('keep this for the parent'), findsOneWidget);

    await tester.tap(find.text('#7'));
    await settleIo(tester);
    navigation.clear();

    await tester.tap(
      find.byTooltip('Open #7 · the callers scan on its own page'),
    );
    await settleIo(tester);

    // The routed page is the child's own: `Place.withSubagent` names it, and
    // its breadcrumb offers Back to the parent.
    expect(written(navigation), '/thread/local/a-1?subagent=7');
    expect(
      find.byTooltip('Back to the conversation that started this subagent'),
      findsOneWidget,
    );
    expect(find.byType(ChildPanel), findsNothing);

    await tester.tap(
      find.byTooltip('Back to the conversation that started this subagent'),
    );
    await settleIo(tester);

    // Back restores the parent's place: its draft and the child the person
    // had open beside it.
    expect(written(navigation), '/thread/local/a-1');
    expect(find.text('keep this for the parent'), findsOneWidget);
    expect(find.byType(ChildPanel), findsOneWidget);
    expect(find.text('#7 · the callers scan'), findsOneWidget);
  });

  testWidgets('Back restores the parent’s focus and reading position', (
    tester,
  ) async {
    final navigation = recordNavigation(tester);
    await pumpStudio(tester, navigation: navigation, parent: _longParent);

    // The person opens the running turn's earlier steps, returns to the live
    // end, scrolls up from it and types in the parent's field: the choices
    // live in the shell-held view state.
    await tester.tap(find.textContaining('earlier steps', findRichText: true));
    await settleIo(tester);
    // Moved by the controller: a drag past the end stretches the content.
    final controller = tester.widget<ListView>(parentList().first).controller!;
    controller.jumpTo(controller.position.maxScrollExtent);
    await settleIo(tester);
    await tester.drag(parentList().first, const Offset(0, 300));
    await settleIo(tester);
    final reading = parentScroll(tester);
    expect(reading, greaterThan(0));

    await tester.enterText(parentField().first, 'keep this for the parent');
    await tester.pump();

    await tester.tap(find.text('#7'));
    await settleIo(tester);
    navigation.clear();
    await tester.tap(
      find.byTooltip('Open #7 · the callers scan on its own page'),
    );
    await settleIo(tester);
    expect(written(navigation), '/thread/local/a-1?subagent=7');

    await tester.tap(
      find.byTooltip('Back to the conversation that started this subagent'),
    );
    await settleIo(tester);

    // Back puts the parent back where it was: the draft is kept, the keyboard
    // is in the field the person was typing in, and the transcript is at the
    // same reading position.
    expect(written(navigation), '/thread/local/a-1');
    expect(find.text('keep this for the parent'), findsOneWidget);
    final field = tester.widget<EditableText>(parentField().first);
    expect(field.focusNode.hasFocus, isTrue);
    expect(parentScroll(tester), moreOrLessEquals(reading, epsilon: 1));
  });

  testWidgets('the parent’s field sends to the parent after a child closes', (
    tester,
  ) async {
    final f = await pumpStudio(tester);

    await tester.tap(find.text('#7'));
    await settleIo(tester);
    expect(find.byType(ChildPanel), findsOneWidget);

    // Escape closes the nearest layer: the child beside the parent.
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await settleIo(tester);
    expect(find.byType(ChildPanel), findsNothing);

    await tester.enterText(
      find.descendant(
        of: find.byType(ThreadComposer),
        matching: find.byType(EditableText),
      ),
      'now write to the parent',
    );
    await tester.tap(
      find.descendant(
        of: find.byType(ThreadComposer),
        matching: find.text('Steer'),
      ),
    );
    await settleIo(tester);

    expect(
      posts(f),
      contains('/api/sessions/a-1/steer'),
      reason: 'the parent’s composer is the parent’s',
    );
    expect(posts(f), isNot(contains('/api/sessions/a-1/subagents/7/steer')));
    expect(posts(f), isNot(contains('/api/sessions/a-1/subagents/7/cancel')));
  });

  testWidgets('a phone opens the child in one sheet', (tester) async {
    await pumpStudio(tester, size: const Size(390, 844));

    // The roster is in the inspector's sheet below the medium width.
    await tester.tap(find.byTooltip('Inspector'));
    await settleIo(tester);
    expect(find.text('Inspector'), findsOneWidget);

    await tester.tap(find.text('#7'));
    await settleIo(tester);

    // One sheet, and it is the child's: the roster's sheet closed as the
    // child's opened.
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.byType(ChildPanel), findsOneWidget);
    expect(find.text('Inspector'), findsNothing);
    expect(find.text('#7 · the callers scan'), findsOneWidget);
    expect(find.text('Steer #7 · the callers scan…'), findsOneWidget);
  });
}

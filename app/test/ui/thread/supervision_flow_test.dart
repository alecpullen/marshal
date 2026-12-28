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
import 'package:marshal_app/src/ui/inspector/session_overview.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/thread/child_panel.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/screens.dart'
    show screens, supervisionChildSnapshot, supervisionNow, supervisionSnapshot;
import '../../support/fake_services.dart';
import '../../support/studio_app.dart';

/// Session supervision acceptance (supervision plan 09): the approved laptop
/// layout and narrow screens, driven over a real stack fixture and a real
/// Studio shell.
///
/// The fixture is the one the registered “session supervision” screens draw:
/// one of nine steps complete, the second active, a plan stale 32m, five
/// running agents #6–10 (HTTP, controller, lifecycle, recovery and Studio
/// UI), one concurrent job, 38k of 1M context, a steering message and two
/// snapshot warnings.
void main() {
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

  /// The Studio, opened on the parent's thread, wide enough for the docked
  /// Overview: the real stack fixture behind its thread store and the child
  /// #10's own snapshot behind its child store.
  Future<ModelFixture> pumpStudio(
    WidgetTester tester, {
    Size size = const Size(1440, 900),
    double textScale = 1,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.textScaleFactorTestValue = textScale;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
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
              name: 'Ship session supervision',
              status: AgentState.agentRunning,
              lastActive: supervisionNow,
            ),
          ],
        ),
      ], now: supervisionNow),
    );
    final f = fixture!;
    final bridge = f.bridges['local']!;
    bridge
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
        '/api/sessions/a-1/subagents/10/steer',
        const FakeReply(200, body: '{"requestId":"r","status":"accepted"}'),
      )
      ..reply(
        'POST',
        '/api/sessions/a-1/subagents/10/cancel',
        const FakeReply(200, body: '{"cancelled":true}'),
      )
      ..reply(
        'POST',
        '/api/sessions/a-1/subagents/6/steer',
        const FakeReply(200, body: '{"requestId":"r","status":"accepted"}'),
      )
      ..reply(
        'POST',
        '/api/sessions/a-1/subagents/6/cancel',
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
          // Each place opens its own store from the same real fixture, the
          // way the shell builds one per place.
          threadStore: (thread) => StackStore.seeded(supervisionSnapshot()),
          subagentStore: (thread, subagentId) =>
              StackStore.seeded(supervisionChildSnapshot(id: subagentId)),
          childThreadFor: (thread, subagentId, parent, child) =>
              ChildThreadModel(
                sessionId: thread.id,
                subagentId: subagentId,
                parent: parent,
                store: child,
                // The child's own commands go through the host's real client,
                // so a test reads the route each one was sent to.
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

  /// The tool row that holds [text].
  ToolRow toolRowOf(WidgetTester tester, String text) => tester.widget<ToolRow>(
    find.ancestor(of: find.text(text), matching: find.byType(ToolRow)),
  );

  testWidgets(
    'a folded activity, a child expanded and Back, then the plan jump and '
    'the return to live',
    (tester) async {
      final navigation = recordNavigation(tester);
      await pumpStudio(tester);

      // The fixture's steering and its two snapshot warnings are drawn: the
      // rollback loss leads the collapsed warnings.
      expect(find.text('You steered'), findsOneWidget);
      expect(
        find.text('Keep the five agents listed while the plan stays open.'),
        findsOneWidget,
      );
      expect(
        find.text('Rollback protection failed: the worktree cannot be undone'),
        findsOneWidget,
      );
      expect(find.textContaining('2 occurrences'), findsNothing);

      // A finished step opens on its calls, where the two reads are one
      // folded activity.
      await tester.tap(find.byType(StepHeader).first);
      await settleIo(tester);
      expect(find.text('×2'), findsOneWidget);
      expect(find.text('internal/viewmodel/band.go'), findsNothing);
      await tester.tap(find.text('×2'));
      await settleIo(tester);

      // Expanded, each call is drawn, and both occurrences stay behind the
      // notice's Details.
      expect(find.text('internal/viewmodel/band.go'), findsOneWidget);
      expect(find.text('×2'), findsOneWidget);
      await tester.scrollUntilVisible(
        find.text('Details'),
        100,
        scrollable: find
            .descendant(
              of: find.byType(Transcript),
              matching: find.byType(Scrollable),
            )
            .first,
      );
      await tester.ensureVisible(find.text('Details'));
      await settleIo(tester);
      await tester.tap(find.text('Details'));
      await settleIo(tester);
      expect(find.textContaining('2 occurrences'), findsOneWidget);

      // The Overview's roster opens the child #10 beside the parent: the
      // roster sits below the plan, so it is scrolled into reach first.
      await tester.ensureVisible(find.text('#10'));
      await tester.pump();
      await tester.tap(find.text('#10'));
      await settleIo(tester);
      expect(find.byType(ChildPanel), findsOneWidget);
      expect(find.text('#10 · Studio UI'), findsOneWidget);
      expect(find.text('Steer #10 · Studio UI…'), findsOneWidget);
      expect(find.text('Stop #10 · Studio UI'), findsOneWidget);
      expect(find.text('Draw the Overview panel'), findsOneWidget);

      // Expanding opens the child's own page with the parent's breadcrumb.
      navigation.clear();
      await tester.tap(find.byTooltip('Open #10 · Studio UI on its own page'));
      await settleIo(tester);
      expect(written(navigation), '/thread/local/a-1?subagent=10');
      expect(find.byType(ChildPanel), findsNothing);
      expect(
        find.byTooltip('Back to the agent that started this subagent'),
        findsOneWidget,
      );
      expect(
        find.text('Build the supervision sheet for narrow windows.'),
        findsOneWidget,
      );

      await tester.tap(
        find.byTooltip('Back to the agent that started this subagent'),
      );
      await settleIo(tester);

      // Back restores the parent's place and the child it had beside it.
      expect(written(navigation), '/thread/local/a-1');
      expect(find.byType(ChildPanel), findsOneWidget);
      expect(find.text('#10 · Studio UI'), findsOneWidget);

      // Closing the child gives the parent's conversation the whole window
      // back, and the docked Overview with the plan is drawn again.
      await tester.tap(find.byTooltip('Close #10 · Studio UI'));
      await settleIo(tester);
      expect(find.byType(ChildPanel), findsNothing);
      expect(find.text('Map the fixtures and their readers'), findsOneWidget);
      expect(find.text('1 of 9 done'), findsOneWidget);
      expect(find.text('Stale plan · 32m'), findsOneWidget);
      expect(find.text('38k of 1M'), findsOneWidget);
      expect(find.text('5 running'), findsOneWidget);

      // The group is still open: no call is selected yet. Collapsed again,
      // the plan's first step points at the first read, and the jump unfolds
      // the group and selects that call.
      expect(find.text('internal/viewmodel/band.go'), findsOneWidget);
      expect(toolRowOf(tester, '148 lines').selected, isFalse);
      expect(toolRowOf(tester, '96 lines').selected, isFalse);
      await tester.tap(find.widgetWithText(ToolRow, '×2'));
      await settleIo(tester);
      expect(find.text('internal/viewmodel/band.go'), findsNothing);
      expect(find.text('148 lines'), findsNothing);

      await tester.tap(find.text('Map the fixtures and their readers'));
      await settleIo(tester);
      expect(find.text('internal/viewmodel/band.go'), findsOneWidget);
      expect(toolRowOf(tester, '148 lines').selected, isTrue);
      expect(toolRowOf(tester, '96 lines').selected, isFalse);

      // Opening a call makes the inspector follow it, and Back to live
      // returns to the live end.
      await tester.tap(find.text('internal/viewmodel/band.go'));
      await settleIo(tester);
      expect(find.textContaining('Following '), findsOneWidget);
      expect(find.text('Back to live'), findsWidgets);

      await tester.tap(find.text('Back to live').first);
      await settleIo(tester);
      expect(find.textContaining('Following '), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('one active child, and steering it sends no parent command', (
    tester,
  ) async {
    final f = await pumpStudio(tester);

    await tester.ensureVisible(find.text('#10'));
    await tester.pump();
    await tester.tap(find.text('#10'));
    await settleIo(tester);
    expect(find.byType(ChildPanel), findsOneWidget);
    expect(find.text('#10 · Studio UI'), findsOneWidget);

    await tester.enterText(childField().first, 'check the narrow sheet first');
    await tester.tap(
      find.descendant(of: find.byType(ChildPanel), matching: find.text('Send')),
    );
    await settleIo(tester);

    expect(
      posts(f),
      contains('/api/sessions/a-1/subagents/10/steer'),
      reason: 'the steer is the child’s own command',
    );
    expect(
      posts(f),
      isNot(contains('/api/sessions/a-1/steer')),
      reason: 'the parent’s turn is never steered by a child’s field',
    );
    expect(find.text('Queued for the subagent'), findsOneWidget);

    // One child at a time: the row that started #6 replaces the one beside
    // the parent.
    await tester.ensureVisible(find.text('Subagent #6'));
    await tester.pump();
    await tester.tap(find.text('Subagent #6'));
    await settleIo(tester);
    expect(find.byType(ChildPanel), findsOneWidget);
    expect(find.text('#6 · HTTP'), findsOneWidget);
    expect(find.text('#10 · Studio UI'), findsNothing);
    expect(find.text('Steer #6 · HTTP…'), findsOneWidget);
    expect(find.text('Steer #10 · Studio UI…'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a phone opens the sheet, wraps the plan and closes it again', (
    tester,
  ) async {
    await pumpStudio(tester, size: const Size(390, 844));

    // The narrow conversation keeps the compact strip's active step and
    // running count, and the parent's composer stays above the fold.
    expect(find.text('Step 2 of 9'), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);
    expect(find.text('Steer the agent…'), findsOneWidget);

    // The header's Inspector control opens the one sheet.
    await tester.tap(find.byTooltip('Inspector'));
    await settleIo(tester);
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Inspector'), findsOneWidget);
    // The sheet's expanded plan, and the compact strip's window behind it.
    expect(find.text('Work plan'), findsNWidgets(2));
    expect(find.text('Stale plan · 32m'), findsNWidgets(2));

    // The long task wraps in the expanded plan rather than truncating.
    final wrapped = find.text(
      'Update the fixtures the gate named and write down what changed',
    );
    expect(wrapped, findsOneWidget);
    final text = tester.widget<Text>(wrapped);
    expect(text.maxLines, isNull);
    expect(text.overflow, isNull);

    // The roster opens the child in one sheet of its own, with its steering
    // target and composer drawn. The Overview's list builds only what it
    // draws, so the roster is scrolled into reach.
    await tester.scrollUntilVisible(
      find.text('#10'),
      200,
      scrollable: find
          .descendant(
            of: find.byType(SessionOverviewPanel),
            matching: find.byType(Scrollable),
          )
          .first,
    );
    await tester.pump();
    await tester.tap(find.text('#10'));
    await settleIo(tester);
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.byType(ChildPanel), findsOneWidget);
    expect(find.text('Inspector'), findsNothing);
    expect(find.text('Steer #10 · Studio UI…'), findsOneWidget);
    expect(find.text('Stop #10 · Studio UI'), findsOneWidget);

    // The sheet's Close gives the conversation back.
    await tester.tap(find.byTooltip('Close'));
    await settleIo(tester);
    expect(find.byType(Sheet), findsNothing);
    expect(find.text('Step 2 of 9'), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);
    expect(find.text('Steer the agent…'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  /// One registered “session supervision” screen, as the rendered PNGs draw
  /// it: the failure and parked-transcript cases keep their own fixture.
  Widget registeredSupervision(String name) =>
      screens.firstWhere((screen) => screen.name == name).ready();

  /// Pumps one registered supervision screen, ready, at [size] and [textScale].
  Future<void> pumpRegistered(
    WidgetTester tester,
    String name, {
    Size size = const Size(1440, 900),
    double textScale = 1,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.textScaleFactorTestValue = textScale;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: registeredSupervision(name)),
    );
    await tester.pump();
  }

  testWidgets('the keyboard traverses the overview and presses its controls', (
    tester,
  ) async {
    await pumpStudio(tester);

    // The plan's first step is a control: Tab moves the keyboard on to
    // the next control and Shift+Tab back, with focus visible, and Enter
    // opens that step's first recorded beat.
    final step = find.ancestor(
      of: find.text('Map the fixtures and their readers'),
      matching: find.byType(Surface),
    );
    final focus = Focus.of(
      tester.element(
        find.descendant(of: step, matching: find.byType(Row)).first,
      ),
    );
    focus.requestFocus();
    await tester.pump();
    expect(focus.hasFocus, isTrue);

    await tester.sendKeyEvent(LogicalKeyboardKey.tab);
    await tester.pump();
    expect(FocusManager.instance.primaryFocus, isNot(same(focus)));
    await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.tab);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
    await tester.pump();
    expect(focus.hasFocus, isTrue);

    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await settleIo(tester);
    expect(toolRowOf(tester, '148 lines').selected, isTrue);

    // The roster's child row is a control too: Enter opens #10 beside the
    // parent, and Escape closes it again.
    await tester.ensureVisible(find.text('#10'));
    await tester.pump();
    final row = find.ancestor(
      of: find.text('#10'),
      matching: find.byType(Surface),
    );
    Focus.of(
      tester.element(
        find.descendant(of: row, matching: find.byType(Row)).first,
      ),
    ).requestFocus();
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await settleIo(tester);
    expect(find.byType(ChildPanel), findsOneWidget);
    expect(find.text('#10 · Studio UI'), findsOneWidget);

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await settleIo(tester);
    expect(find.byType(ChildPanel), findsNothing);
    expect(find.text('1 of 9 done'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('the laptop overview and the narrow window still read at '
      'twice the text size', (tester) async {
    // The laptop keeps the plan first, the context and the composer, with
    // wrapped text and no sideways scrolling.
    await pumpStudio(tester, textScale: 2);
    expect(find.text('Map the fixtures and their readers'), findsOneWidget);
    expect(find.text('1 of 9 done'), findsOneWidget);
    expect(find.text('Stale plan · 32m'), findsOneWidget);
    expect(find.text('Steer the agent…'), findsOneWidget);
    expect(tester.takeException(), isNull);
    expect([
      for (final s in tester.stateList<ScrollableState>(
        find.byType(Scrollable),
      ))
        if (s.position.axis == Axis.horizontal &&
            s.position.maxScrollExtent > 0)
          s.widget,
    ], isEmpty);

    // The narrow window's registered screen keeps its step, running count
    // and composer at twice the size, and the sheet's expanded plan wraps
    // the long task rather than truncating or overflowing.
    await tester.pumpWidget(const SizedBox.shrink());
    await pumpRegistered(
      tester,
      'session supervision · overview',
      size: const Size(390, 900),
      textScale: 2,
    );
    expect(find.text('Step 2 of 9'), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);
    expect(find.text('1 of 9 done'), findsOneWidget);
    expect(find.text('Steer the agent…'), findsOneWidget);
    expect(tester.takeException(), isNull);

    await tester.tap(find.byTooltip('Inspector'));
    await tester.pump();
    await tester.pump();
    expect(find.byType(Sheet), findsOneWidget);
    final wrapped = find.text(
      'Update the fixtures the gate named and write down what changed',
    );
    expect(wrapped, findsOneWidget);
    final text = tester.widget<Text>(wrapped);
    expect(text.maxLines, isNull);
    expect(text.overflow, isNull);
    expect(tester.takeException(), isNull);
  });

  testWidgets('the phone reads the supervision at 130% text', (tester) async {
    await pumpStudio(tester, size: const Size(390, 844), textScale: 1.3);
    expect(find.text('Step 2 of 9'), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);
    expect(find.text('Steer the agent…'), findsOneWidget);
    expect(tester.takeException(), isNull);

    await tester.tap(find.byTooltip('Inspector'));
    await settleIo(tester);
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Stale plan · 32m'), findsNWidgets(2));
    final wrapped = find.text(
      'Update the fixtures the gate named and write down what changed',
    );
    expect(wrapped, findsOneWidget);
    final text = tester.widget<Text>(wrapped);
    expect(text.maxLines, isNull);
    expect(text.overflow, isNull);
    expect(tester.takeException(), isNull);
  });

  testWidgets('status is written and marked, never only coloured', (
    tester,
  ) async {
    await pumpStudio(tester);

    // The plan's marks: a check for the completed step, the labelled active
    // dot and an open circle for each pending step.
    final panel = find.byType(SessionOverviewPanel);
    expect(
      find.descendant(of: panel, matching: find.byIcon(Glyphs.checkmark)),
      findsOneWidget,
    );
    expect(
      find.descendant(of: panel, matching: find.byIcon(Glyphs.circle)),
      findsNWidgets(7),
    );
    expect(find.text('In progress'), findsOneWidget);
    expect(find.byTooltip('In progress'), findsOneWidget);

    // Each child's status and the running count are written, and each
    // child's dot names its status.
    expect(find.text('Running'), findsNWidgets(5));
    expect(find.byTooltip('Running'), findsAtLeastNWidgets(5));
    expect(find.text('5 running'), findsOneWidget);

    // The stale plan carries its reported age, and the rollback loss is
    // written out even with the two warnings collapsed.
    expect(find.text('Stale plan · 32m'), findsOneWidget);
    expect(
      find.text('Rollback protection failed: the worktree cannot be undone'),
      findsOneWidget,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('a failed or waiting child is named, not just coloured', (
    tester,
  ) async {
    await pumpRegistered(tester, 'session supervision · attention');

    // The strip counts the waiting request and the ask is pinned; the failed
    // and waiting children say their status in words and name the failure.
    expect(find.text('1 waiting for your answer'), findsOneWidget);
    expect(find.text('Approve shell.run?'), findsOneWidget);
    expect(find.text('Failed'), findsWidgets);
    expect(find.text('needs_you'), findsOneWidget);
    expect(find.textContaining('The gate failed'), findsWidgets);
    expect(find.byTooltip('Failed'), findsWidgets);
    expect(find.byTooltip('needs_you'), findsWidgets);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a parked transcript keeps its report and offers no action', (
    tester,
  ) async {
    await pumpRegistered(tester, 'session supervision · historical report');

    // The recorded outcome, duration and report are kept, and the session
    // facts below the roster say the transcript is parked.
    expect(find.text('Done'), findsWidgets);
    expect(find.text('42s'), findsWidgets);
    expect(find.text('Reviewed the lifecycle transitions.'), findsOneWidget);
    await tester.scrollUntilVisible(
      find.text('Parked'),
      200,
      scrollable: find
          .descendant(
            of: find.byType(SessionOverviewPanel),
            matching: find.byType(Scrollable),
          )
          .first,
    );
    await tester.pump();
    expect(find.text('Parked'), findsOneWidget);

    // A parked transcript answers no drill action: the row is not a control,
    // a tap opens no child, and there is nothing to stop or steer.
    final row = find.ancestor(
      of: find.text('Reviewed the lifecycle transitions.'),
      matching: find.byType(Surface),
    );
    expect(tester.widget<Surface>(row.first).onTap, isNull);
    await tester.tap(
      find.text('Reviewed the lifecycle transitions.'),
      warnIfMissed: false,
    );
    await tester.pump();
    expect(find.byType(ChildPanel), findsNothing);
    expect(find.textContaining('Stop #8'), findsNothing);
    expect(find.textContaining('Steer #8'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('missing evidence stays unknown rather than an action', (
    tester,
  ) async {
    await pumpRegistered(tester, 'session supervision · missing data');

    // No plan, roster, route, context or attached state is invented.
    expect(find.text('Work plan'), findsNothing);
    expect(find.text('No subagents here.'), findsOneWidget);
    expect(find.text('Route'), findsNothing);
    expect(find.text('Context'), findsNothing);
    expect(find.text('Attached'), findsNothing);
    expect(find.text('Host'), findsOneWidget);
    expect(find.byType(ChildPanel), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a terminal-attached session keeps working when Inspect fails', (
    tester,
  ) async {
    await pumpRegistered(tester, 'session supervision · Inspect failure');

    // The session, its attached terminal and its conversation keep
    // drawing beside the failure.
    expect(find.text('Fix the login bug'), findsOneWidget);
    expect(find.text('A terminal is attached'), findsWidgets);
    // The list follows its live end, so the prompt may be above the window.
    expect(
      find.text(
        'Clean up the test fixtures and wire session supervision.',
        skipOffstage: false,
      ),
      findsOneWidget,
    );
    expect(find.text('Steer the agent…'), findsOneWidget);

    // The failure stays inside Inspect, marking the last good detail as
    // stale, offering the retry and folding the technical details behind
    // Details.
    expect(find.text('Last updated 4m ago'), findsOneWidget);
    expect(find.text('This detail may be behind.'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    expect(find.text('Read internal/acp/stack.go'), findsOneWidget);
    expect(find.textContaining('Read 148 lines.'), findsOneWidget);
    expect(find.text('Technical details'), findsOneWidget);
    expect(find.textContaining('bridge_faulted'), findsNothing);
    final technical = find.ancestor(
      of: find.text('Technical details'),
      matching: find.byType(Notice),
    );
    await tester.tap(
      find.descendant(of: technical, matching: find.text('Details')),
    );
    await tester.pump();
    expect(find.textContaining('bridge_faulted'), findsOneWidget);

    // A session's inspector offers no agent-only tab, and no child
    // controls appear: the unsupported actions are not drawn.
    expect(find.text('Overview'), findsOneWidget);
    expect(find.text('Inspect'), findsOneWidget);
    expect(find.text('Changes'), findsNothing);
    expect(find.text('Files'), findsNothing);
    expect(find.text('Terminal'), findsNothing);
    expect(find.text('Preview'), findsNothing);
    expect(find.byType(ChildPanel), findsNothing);
    expect(tester.takeException(), isNull);
  });
}

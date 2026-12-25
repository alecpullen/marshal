import 'dart:async';
import 'dart:convert';

import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';
import 'package:marshal_app/src/ui/marshal/talk_unsent.dart';
import 'package:marshal_app/src/ui/shared/agent_permission_box.dart';

import '../../support/kit.dart';
import '../../support/talk_screens.dart';
import '../../support/talk_script.dart';
import 'support.dart';

Thread _idleThread() => Thread(
  id: 't-1',
  title: 'Export to CSV',
  projectIDs: const [],
  state: ThreadState.threadIdle,
  line: 'Waiting for you',
  sessionID: 's-1',
  revision: 1,
  createdAt: talkNow.subtract(const Duration(minutes: 2)).toIso8601String(),
  activeAt: talkNow.subtract(const Duration(minutes: 2)).toIso8601String(),
);

Future<void> _settle(WidgetTester tester) async {
  for (var i = 0; i < 8; i++) {
    await tester.pump();
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 20)),
    );
  }
  await tester.pump();
}

Future<TalkDesk> _pumpNew(WidgetTester tester, TalkScript script) async {
  final desk = TalkDesk(
    store: TalkFixtureStore(),
    clientFor: script.client,
    threads: script.threads,
  );
  await pumpKit(
    tester,
    SizedBox(
      width: 1440 - 32,
      height: 900 - 32,
      child: NewTalkPage(desk: desk, onOpen: (_) {}),
    ),
    width: 1440,
    height: 900,
  );
  await _settle(tester);
  return desk;
}

void main() {
  testWidgets('a failed thread shows its message and Send again', (
    tester,
  ) async {
    final thread = talkUnsentThread();
    final script = TalkScript(thread: thread);
    await pumpThread(tester, script);

    expect(find.text(thread.line), findsOneWidget);
    expect(find.text(thread.unsent!.text), findsOneWidget);
    expect(find.text('2 attachments'), findsOneWidget);
    expect(find.text('Send again'), findsOneWidget);
  });

  testWidgets('Send again posts one resend', (tester) async {
    final script = TalkScript(thread: talkUnsentThread())
      ..gate = Completer<void>();
    await pumpThread(tester, script);

    await tester.tap(find.text('Send again'), warnIfMissed: false);
    await tester.tap(find.text('Send again'), warnIfMissed: false);
    await tester.pump();
    expect(find.text('Sending'), findsOneWidget);

    script.gate!.complete();
    await settle(tester);
    final resends = script.sent.where((r) => r.path.endsWith('/resend'));
    expect(resends, hasLength(1));
    expect(find.text('Send again'), findsOneWidget);
  });

  testWidgets('Send again asks even before the thread has a session', (
    tester,
  ) async {
    final thread = Thread(
      id: 't-1',
      title: 'Export to CSV',
      projectIDs: const ['p-marshal'],
      runner: 'Claude Agent',
      state: ThreadState.threadFailed,
      line: 'Claude Agent may not run here yet.',
      unsent: const ThreadUnsent(text: 'Export the report to CSV.'),
      revision: 1,
      createdAt: talkNow.subtract(const Duration(minutes: 2)).toIso8601String(),
      activeAt: talkNow.subtract(const Duration(minutes: 2)).toIso8601String(),
    );
    final script = TalkScript(thread: thread)
      ..refusePermission = const ['/home/u/marshal'];
    await pumpThread(tester, script);

    await tester.tap(find.text('Send again'), warnIfMissed: false);
    await settle(tester);
    expect(find.text('Allow external agents in marshal?'), findsOneWidget);
    expect(find.text('Allow and send'), findsOneWidget);
  });

  testWidgets('closing the thread answers the open question', (tester) async {
    final thread = talkUnsentThread();
    final script = TalkScript(thread: thread)
      ..refusePermission = const ['/home/u/marshal'];
    final desk = TalkFixtureDesk(
      store: TalkFixtureStore(),
      clientFor: script.client,
      threads: script.threads,
      readPreference: (_) => null,
      writePreference: (_, _) {},
    );
    await pumpKit(
      tester,
      SizedBox(
        width: 1440 - 32,
        height: 900 - 32,
        child: TalkPage(
          desk: desk,
          host: 'local',
          id: 't-1',
          now: talkNow,
          onOpen: (_) {},
        ),
      ),
      width: 1440,
      height: 900,
    );
    await settle(tester);

    await tester.tap(find.text('Send again'), warnIfMissed: false);
    await settle(tester);
    expect(find.text('Allow and send'), findsOneWidget);
    expect(desk.permissionFor('local', 't-1').asking, isNotNull);

    script.change(
      Thread(
        id: thread.id,
        title: thread.title,
        projectIDs: thread.projectIDs,
        runner: thread.runner,
        state: ThreadState.threadClosed,
        line: thread.line,
        unsent: thread.unsent,
        sessionID: thread.sessionID,
        revision: 2,
        createdAt: thread.createdAt,
        activeAt: thread.activeAt,
      ),
    );
    await settle(tester);
    expect(desk.permissionFor('local', 't-1').asking, isNull);
    expect(find.text('Allow and send'), findsNothing);
  });

  testWidgets('the reason is said once', (tester) async {
    final thread = talkUnsentThread();
    final script = TalkScript(thread: thread);
    await pumpThread(tester, script);

    expect(find.textContaining(thread.line), findsOneWidget);
  });

  testWidgets('a refused message asks, allows and sends', (tester) async {
    final script = TalkScript(thread: _idleThread())
      ..refusePermission = const ['/home/u/marshal'];
    await pumpThread(tester, script);

    await tester.enterText(find.byType(EditableText), 'Fix the login');
    await tester.tap(find.byTooltip('Send'));
    await settle(tester);
    expect(find.text('Allow external agents in marshal?'), findsOneWidget);
    expect(find.text('Allow and send'), findsOneWidget);

    await tester.tap(find.text('Allow and send'));
    await settle(tester);
    final paths = [for (final r in script.sent) r.path];
    expect(paths, [
      '/api/threads/t-1/messages',
      '/api/external-agents/projects',
      '/api/threads/t-1/messages',
    ]);
    final messages = script.sent.where((r) => r.path.endsWith('/messages'));
    final bodies = [
      for (final r in messages)
        jsonDecode(jsonEncode(r.body)) as Map<String, dynamic>,
    ];
    expect(bodies[0]['requestId'], bodies[1]['requestId']);
    expect(bodies[1]['text'] as String, 'Fix the login');
  });

  testWidgets('Not now keeps the draft', (tester) async {
    final script = TalkScript(thread: _idleThread())
      ..refusePermission = const ['/home/u/marshal'];
    await pumpThread(tester, script);

    await tester.enterText(find.byType(EditableText), 'Fix the login');
    await tester.tap(find.byTooltip('Send'));
    await settle(tester);
    expect(find.text('Allow and send'), findsOneWidget);

    await tester.tap(find.text('Not now'));
    await settle(tester);
    expect(script.sent.where((r) => r.method == 'PUT'), isEmpty);
    final field = tester.widget<EditableText>(find.byType(EditableText));
    expect(field.controller.text, 'Fix the login');
    expect(
      find.text('Not sent. Claude Agent is not allowed in marshal yet.'),
      findsOneWidget,
    );
  });

  testWidgets('a new thread asks above the box', (tester) async {
    final script = TalkScript()..refusePermission = const ['/home/u/marshal'];
    final desk = await _pumpNew(tester, script);
    expect(desk.startPermission.asking, isNull);

    await tester.enterText(find.byType(EditableText), 'Fix the login');
    await tester.tap(find.byTooltip('Send'));
    await _settle(tester);
    expect(find.text('Allow external agents in marshal?'), findsOneWidget);
    expect(find.text('Allow and send'), findsOneWidget);
    final boxTop = tester.getRect(find.text('Allow and send')).top;
    final fieldTop = tester.getRect(find.byType(EditableText)).top;
    expect(boxTop, lessThan(fieldTop));
  });

  testWidgets('leaving the page answers Not now', (tester) async {
    final script = TalkScript()..refusePermission = const ['/home/u/marshal'];
    final desk = await _pumpNew(tester, script);
    final box = desk.blank;

    await tester.enterText(find.byType(EditableText), 'Fix the login');
    await tester.tap(find.byTooltip('Send'));
    await _settle(tester);
    expect(desk.startPermission.asking, isNotNull);

    await tester.pumpWidget(const SizedBox.shrink());
    await _settle(tester);
    expect(desk.startPermission.asking, isNull);
    expect(
      box.failure,
      'Not sent. Claude Agent is not allowed in marshal yet.',
    );
    expect(desk.draft.draft, 'Fix the login');
  });

  testWidgets('several projects are named', (tester) async {
    final script = TalkScript()
      ..refusePermission = const ['/home/u/marshal', '/home/u/alpha'];
    await _pumpNew(tester, script);

    await tester.enterText(find.byType(EditableText), 'Fix the login');
    await tester.tap(find.byTooltip('Send'));
    await _settle(tester);
    expect(find.text('Allow external agents in 2 projects?'), findsOneWidget);
    expect(find.text('marshal, alpha'), findsOneWidget);
  });

  testWidgets('the box fits at 390', (tester) async {
    await pumpKit(
      tester,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          AgentPermissionBox(
            projects: const [
              '/home/u/a-very-long-project-name-that-keeps-going-and-going',
            ],
            agent: 'Claude Agent',
            action: 'Allow and send',
            busy: false,
            onAllow: () {},
            onDecline: () {},
          ),
          const SizedBox(height: 8),
          TalkUnsent(
            reason: 'Claude Agent may not run in that project yet.',
            unsent: ThreadUnsent(
              text: List.filled(40, 'Export the report to CSV.').join(' '),
              attachments: 3,
            ),
            onResend: () async {},
          ),
        ],
      ),
      width: 390,
      height: 844,
    );
    await tester.pump();
    expect(tester.takeException(), isNull);
  });
}

import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/backlog_picks.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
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

  Finder bubble(String words) =>
      find.descendant(of: find.byType(TurnPrompt), matching: find.text(words));

  testWidgets('a first message shows at once, and on its thread’s page', (
    tester,
  ) async {
    final script = TalkScript(thread: _idleThread())
      ..creating = Completer<void>();
    final desk = TalkDesk(
      store: TalkFixtureStore(),
      clientFor: script.client,
      threads: script.threads,
    );
    final made = <String>[];
    desk.onStarted = (host, thread) => made.add(thread.id);
    await pumpKit(
      tester,
      SizedBox(
        width: 1440 - 32,
        height: 900 - 32,
        child: NewTalkPage(
          desk: desk,
          onOpen: (place) => made.add(place.talk ?? ''),
        ),
      ),
      width: 1440,
      height: 900,
    );
    await _settle(tester);

    await tester.enterText(find.byType(EditableText), 'Fix the login');
    await tester.tap(find.byTooltip('Send'));
    await tester.pump();

    expect(bubble('Fix the login'), findsOneWidget);
    expect(find.text('What should we build?'), findsNothing);
    final field = tester.widget<EditableText>(find.byType(EditableText));
    expect(field.controller.text, '');
    await tester.enterText(find.byType(EditableText), 'and the logout');

    script.creating!.complete();
    await _settle(tester);
    expect(made, ['t-1']);
    expect(desk.draft.draft, '');

    await pumpThread(tester, script, desk: desk);
    expect(bubble('Fix the login'), findsOneWidget);
    final next = tester.widget<EditableText>(find.byType(EditableText));
    expect(next.controller.text, 'and the logout');
  });

  testWidgets('a thread that cannot be made gives the box back as it was', (
    tester,
  ) async {
    final script = TalkScript()
      ..creating = Completer<void>()
      ..createRefusal = 'the host is out of room';
    final desk = await _pumpNew(tester, script);
    desk.picks.set(desk.start().place!.key, const [
      BacklogPick(id: 'b-1', title: 'Tidy the fixtures'),
    ]);
    await tester.pump();
    desk.blank.attach('notes.txt', Uint8List.fromList(utf8.encode('one')));
    await tester.enterText(find.byType(EditableText), 'Fix the login');
    await tester.tap(find.byTooltip('Send'));
    await tester.pump();
    expect(find.text('What should we build?'), findsNothing);

    script.creating!.complete();
    await _settle(tester);
    expect(find.text('What should we build?'), findsOneWidget);
    final field = tester.widget<EditableText>(find.byType(EditableText));
    expect(field.controller.text, 'Fix the login');
    expect(desk.blank.attachments.single.name, 'notes.txt');
    expect(desk.picks.of(desk.start().place!.key), hasLength(1));
    expect(find.textContaining('the host is out of room'), findsOneWidget);
  });

  testWidgets('a message not sent keeps to the transcript’s column', (
    tester,
  ) async {
    final script = TalkScript(thread: talkUnsentThread());
    final desk = TalkFixtureDesk(
      store: TalkFixtureStore(),
      clientFor: script.client,
      threads: script.threads,
      readPreference: (_) => null,
      writePreference: (_, _) {},
    );
    for (final width in [390.0, 1440.0]) {
      await pumpKit(
        tester,
        SizedBox(
          width: width - 32,
          height: 900 - 32,
          child: TalkPage(
            key: ValueKey(width),
            desk: desk,
            host: 'local',
            id: 't-1',
            now: talkNow,
            storeFor: (_) => StackStore.seeded(talkWaitingTranscript),
            onOpen: (_) {},
          ),
        ),
        width: width,
        height: 900,
      );
      await settle(tester);

      final edges = [
        for (final words in [
          talkWaitingTranscript.nodes[1].message!.content,
          talkUnsentThread().unsent!.text,
        ])
          tester
              .getRect(
                find
                    .ancestor(
                      of: bubble(words),
                      matching: find.byType(DecoratedBox),
                    )
                    .first,
              )
              .right,
      ];
      expect(edges[1], edges[0], reason: 'at $width wide');
    }
  });
}

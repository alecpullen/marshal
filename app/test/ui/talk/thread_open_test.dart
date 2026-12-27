import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/threads_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../support/talk_screens.dart';

void main() {
  Future<void> pumpTalk(WidgetTester tester, TalkPage page) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SizedBox(width: 900, height: 800, child: page),
      ),
    );
    for (var i = 0; i < 10; i++) {
      await tester.pump(const Duration(milliseconds: 10));
    }
  }

  TalkPage page({
    StackStore Function(String session)? storeFor,
    List<Thread>? threads,
    List<inbox.Ask> asks = const [],
    TalkDesk? desk,
  }) => TalkPage(
    desk: desk ?? talkDesk(threads: threads),
    host: 'local',
    id: 't-1',
    now: talkNow,
    asks: asks,
    storeFor: storeFor,
    onOpen: (_) {},
  );

  testWidgets('a thread that cannot be opened says why and offers Try again', (
    tester,
  ) async {
    await pumpTalk(tester, page(storeFor: (_) => talkFailedStore()));

    expect(find.text('This session belongs to someone else.'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    expect(find.byType(Transcript), findsOneWidget);
  });

  testWidgets('a thread that cannot be opened still offers what waits', (
    tester,
  ) async {
    await pumpTalk(
      tester,
      page(storeFor: (_) => talkFailedStore(), asks: [talkWaitingAsk(1)]),
    );

    expect(find.text('This session belongs to someone else.'), findsOneWidget);
    expect(find.text('Which columns should it have?'), findsOneWidget);
    expect(find.text('Name and date'), findsOneWidget);
  });

  testWidgets('Try again opens it and draws the transcript', (tester) async {
    final store = talkFailedStore(
      recover: true,
      snapshot: talkWaitingTranscript,
    );
    await pumpTalk(tester, page(storeFor: (_) => store));

    expect(find.text('This session belongs to someone else.'), findsOneWidget);
    await tester.tap(find.text('Try again'));
    for (var i = 0; i < 10; i++) {
      await tester.pump(const Duration(milliseconds: 10));
    }

    expect(find.byType(Transcript), findsOneWidget);
    expect(find.text('I want to export the report to CSV.'), findsOneWidget);
    expect(find.text('This session belongs to someone else.'), findsNothing);
  });

  testWidgets('losing the connection keeps the transcript and says so', (
    tester,
  ) async {
    var fail = false;
    final client = BridgeClient(TalkTransport());
    final store = StackStore(
      client,
      's-1',
      events: () => client.sessionEvents('s-1'),
      opener: () async {},
      fetcher: (_, _) async {
        if (fail) {
          throw BridgeFailure(
            503,
            '{"error":"The connection to the agent was lost."}',
          );
        }
        return talkWaitingTranscript;
      },
    );
    await pumpTalk(tester, page(storeFor: (_) => store));
    expect(find.text('I want to export the report to CSV.'), findsOneWidget);

    fail = true;
    await store.reopen();
    for (var i = 0; i < 10; i++) {
      await tester.pump(const Duration(milliseconds: 10));
    }

    expect(find.byType(Transcript), findsOneWidget);
    expect(find.text('I want to export the report to CSV.'), findsOneWidget);
    expect(find.text('The connection to the agent was lost.'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
  });

  testWidgets('a session closed while idle says why and offers Reopen', (
    tester,
  ) async {
    final client = BridgeClient(TalkTransport());
    final store = StackStore(
      client,
      's-1',
      events: () => client.sessionEvents('s-1'),
      opener: () async {},
      fetcher: (_, _) async {
        throw BridgeFailure(404, '{"error":"No session is open."}');
      },
    );
    await pumpTalk(tester, page(storeFor: (_) => store));

    expect(find.text('This agent was closed while idle.'), findsOneWidget);
    expect(find.text('Reopen'), findsOneWidget);
    expect(find.byType(Transcript), findsOneWidget);
  });

  testWidgets('a host with no transcript says so instead of nothing', (
    tester,
  ) async {
    final client = BridgeClient(TalkTransport());
    final store = StackStore(
      client,
      's-1',
      events: () => client.sessionEvents('s-1'),
      opener: () async {},
      fetcher: (_, _) async {
        throw BridgeFailure(501, '{"error":"No stack for this session."}');
      },
    );
    await pumpTalk(tester, page(storeFor: (_) => store));

    expect(find.text('This transcript is not available'), findsOneWidget);
    expect(find.text('This agent has no transcript to read.'), findsOneWidget);
    expect(find.byType(Transcript), findsOneWidget);
  });

  testWidgets('the reason is written once', (tester) async {
    await pumpTalk(
      tester,
      page(
        storeFor: (_) => talkFailedStore(),
        threads: [
          talkThread(
            't-1',
            'Export to CSV',
            ThreadState.threadFailed,
            'This session belongs to someone else.',
            session: 's-1',
          ),
        ],
      ),
    );

    expect(find.text('This session belongs to someone else.'), findsOneWidget);
  });

  testWidgets('Run again posts the stopped prompt and keeps the draft', (
    tester,
  ) async {
    final sent = <String>[];
    await pumpTalk(
      tester,
      page(
        desk: RecordingTalkDesk(sent),
        storeFor: (_) => StackStore.seeded(talkRestartedTranscript),
      ),
    );

    expect(find.text('Stopped by a restart'), findsOneWidget);
    expect(find.text('Also check the phone'), findsOneWidget);
    await tester.enterText(find.byType(EditableText), 'Keep this draft');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Run again'));
    for (var i = 0; i < 4; i++) {
      await tester.pump(const Duration(milliseconds: 10));
    }
    expect(sent, ['I want to export the report to CSV.']);
    expect(find.text('Keep this draft'), findsOneWidget);
  });
}

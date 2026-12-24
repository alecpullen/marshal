import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/threads_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide AskKind, AskAction;
import 'package:marshal_app/src/ui/marshal/talk_page.dart';

import '../../support/kit.dart';
import '../../support/talk_screens.dart';
import 'support.dart';

class _TwoHosts extends TalkFixtureStore {
  @override
  List<HostView> get hosts => [
    ...super.hosts,
    HostView(
      name: 'studio',
      kind: HostKind.server,
      reach: HostReach.live,
      lastContact: talkNow,
    ),
  ];
}

void main() {
  Future<void> pump(WidgetTester tester, TalkFixtureStore store) async {
    final thread = talkThreads.first;
    final desk = TalkFixtureDesk(
      store: store,
      clientFor: talkClient,
      threads: talkDesk().threads,
    );
    await pumpKit(
      tester,
      SizedBox(
        width: 358,
        height: 800,
        child: TalkPage(
          desk: desk,
          host: 'local',
          id: 't-1',
          now: talkNow,
          onOpen: (_) {},
          asks: [
            Ask(
              host: 'local',
              id: 'q-1',
              sessionId: 's-1',
              kind: AskKind.question,
              thread: talkRef('local', thread),
              title: 'Which columns should it have?',
              body: '',
              actions: const [],
              since: talkNow.subtract(const Duration(minutes: 1)),
              source: AskSource.fleet,
              project: '',
              scope: AskScope.everyone,
            ),
          ],
        ),
      ),
      width: 390,
      height: 844,
    );
    await settle(tester);
  }

  testWidgets('one host is not named over a question in a thread', (t) async {
    await pump(t, TalkFixtureStore());

    expect(find.text('Which columns should it have?'), findsOneWidget);
    expect(find.text('On local'), findsNothing);
  });

  testWidgets('several hosts are', (t) async {
    await pump(t, _TwoHosts());

    expect(find.text('On local'), findsOneWidget);
  });
}

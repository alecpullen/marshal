import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_list_model.dart'
    show planChangeWaitingLabel;
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_progress.dart';
import 'package:marshal_app/src/model/thread_wake.dart';
import 'package:marshal_app/src/ui/factory/plan_change_card.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/talk_items.dart';
import 'package:marshal_app/src/ui/marshal/talk_list.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';
import 'package:marshal_app/src/ui/now/now_asks.dart';

import '../../support/kit.dart';
import '../../support/talk_items.dart';
import '../../support/talk_screens.dart';
import 'support.dart';

void main() {
  final threadItems = [for (var i = 0; i < 2; i++) talkThreadItem(talkItem(i))];

  Future<List<Place>> pump(
    WidgetTester tester, {
    required TalkItemsTransport transport,
    required Thread thread,
    List<FactoryItem>? items,
    TalkWork? work,
    double width = 1440,
  }) async {
    final opened = <Place>[];
    final desk = TalkItemsDesk(
      store: TalkFixtureStore(),
      clientFor: (_) => BridgeClient(transport),
      threads: talkItemsList(thread: thread),
    );
    await pumpKit(
      tester,
      SizedBox(
        width: width - 32,
        height: 1400,
        child: TalkPage(
          desk: desk,
          host: 'local',
          id: 't-1',
          now: talkNow,
          work: work ?? talkWork(items ?? [talkItem(0), talkItem(1)]),
          onOpen: opened.add,
        ),
      ),
      width: width,
      height: 1500,
    );
    await settle(tester);
    return opened;
  }

  group('a wake-up', () {
    testWidgets('is one line that opens, and never the person\'s words', (
      tester,
    ) async {
      await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread(threadItems),
      );
      expect(find.text('2 work items asked something'), findsOneWidget);
      expect(find.textContaining('marshal-thread-update'), findsNothing);
      expect(find.textContaining('Never guess'), findsNothing);
      expect(find.textContaining('Three reviews'), findsNothing);

      await tester.tap(find.text('2 work items asked something'));
      await tester.pump();
      expect(find.textContaining('Three reviews'), findsOneWidget);
      expect(find.textContaining('wi-1'), findsNothing);
      expect(find.textContaining('q-1'), findsNothing);
    });

    test('its ids reach no search or copy', () {
      final store = StackStore.seeded(talkItemsTranscript);
      final text = store.plainText('msg:3');
      expect(text, startsWith('2 work items asked something'));
      expect(text, contains('Should an old token be kept'));
      for (final hidden in ['marshal-thread-update', 'wi-1', 'q-1', 'guess']) {
        expect(text, isNot(contains(hidden)));
      }
      expect(store.node('msg:3')!.message!.content, isNot(contains('[')));
    });

    test('one sent after a lost session is still the same update', () {
      final wake = ThreadWake.of(talkRestartedWakePrompt)!;
      expect(talkRestartedWakePrompt, startsWith(threadUpdatePrefix));
      expect(talkRestartedWakePrompt, contains('started again'));
      expect(
        [for (final each in wake.asked) each.title],
        ['Sign-in', 'Switcher'],
      );
      expect(wake.words, '2 work items asked something');
      for (final hidden in ['Keep this one', 'not an item', 'wi-1', 'q-1']) {
        expect(wake.text, isNot(contains(hidden)));
      }
    });

    test('only the exact prefix at the very start counts', () {
      for (final typed in [
        ' $talkWakePrompt',
        'Why did I get $talkWakePrompt',
        '[marshal-thread-updates] hello',
      ]) {
        expect(ThreadWake.of(typed), isNull);
      }
    });
  });

  group('progress', () {
    testWidgets('nothing is read for a thread without items', (tester) async {
      final transport = TalkItemsTransport();
      await pump(tester, transport: transport, thread: talkItemsThread([]));
      expect(transport.asked, 0);
      expect(find.textContaining('work item'), findsNWidgets(1));
    });

    test('it is read again only when the items say something new', () async {
      final transport = TalkItemsTransport(progress: talkProgress(threadItems));
      final model = ThreadProgressModel(
        threadId: 't-1',
        clientFor: () => BridgeClient(transport),
      );
      final thread = talkItemsThread(threadItems);
      model
        ..follow(thread)
        ..follow(thread);
      await pumpEventQueue();
      expect(transport.asked, 1);

      model.follow(
        talkItemsThread([
          talkThreadItem(talkItem(0), line: 'Merged'),
          threadItems[1],
        ]),
      );
      await pumpEventQueue();
      expect(transport.asked, 2);
      expect(model.lines, isNotEmpty);

      // A read that fails keeps what it had.
      transport.status = 500;
      final held = model.lines;
      model.follow(talkItemsThread([threadItems[0]]));
      await pumpEventQueue();
      expect(model.failure, isNotNull);
      expect(model.lines, held);
      model.dispose();
    });

    test('lines keep their order and their turn as new ones arrive', () {
      final store = StackStore.seeded(talkItemsTranscript);
      ProgressEntry at(String time, String text) => ProgressEntry(
        at: DateTime.parse('2026-11-17T$time:00Z'),
        itemId: 'wi-0',
        title: 'Accounts',
        text: text,
      );
      final lines = [at('03:10', 'a'), at('03:20', 'b'), at('03:55', 'c')];
      Map<String, List<String>> placed(List<ProgressEntry> all) => {
        for (final MapEntry(:key, :value) in progressByTurn(store, all).entries)
          key: [for (final line in value) line.text],
      };
      expect(placed(lines), {
        'turn:1': ['a', 'b'],
        'turn:2': ['c'],
      });
      expect(placed([...lines, at('04:00', 'd')]), {
        'turn:1': ['a', 'b'],
        'turn:2': ['c', 'd'],
      });
    });

    testWidgets('lines name their item and sit between the turns', (
      tester,
    ) async {
      await pump(
        tester,
        transport: TalkItemsTransport(progress: talkProgress(threadItems)),
        thread: talkItemsThread(threadItems),
      );
      final first = find.textContaining('Accounts · Approved');
      final wake = find.text('2 work items asked something');
      final later = find.textContaining('Accounts · Review started');
      expect(tester.getTopLeft(first).dy, lessThan(tester.getTopLeft(wake).dy));
      expect(
        tester.getTopLeft(later).dy,
        greaterThan(tester.getTopLeft(wake).dy),
      );
    });

    testWidgets('a failed read leaves the talk, and can be tried again', (
      tester,
    ) async {
      final transport = TalkItemsTransport(
        progress: talkProgress(threadItems),
        status: 500,
      );
      await pump(
        tester,
        transport: transport,
        thread: talkItemsThread(threadItems),
      );
      expect(find.textContaining('could not be read'), findsOneWidget);
      expect(find.textContaining('Done. They build in order'), findsOneWidget);
      transport.status = 200;
      await tester.tap(find.text('Try again'));
      await settle(tester);
      expect(find.textContaining('could not be read'), findsNothing);
      expect(find.textContaining('Approved'), findsWidgets);
    });

    testWidgets('a daemon without the route says nothing', (tester) async {
      await pump(
        tester,
        transport: TalkItemsTransport(status: 404),
        thread: talkItemsThread(threadItems),
      );
      expect(find.textContaining('could not be read'), findsNothing);
    });
  });

  group('the asks of its items', () {
    testWidgets('one merge ask, two places, one request a press', (
      tester,
    ) async {
      final presses = <String>[];
      final held = Completer<void>();
      final desk = NowAskDesk(onChanged: () {});
      final work = talkWork(
        [talkItem(0)],
        desk: desk,
        presses: presses,
        held: held.future,
      );
      final entry = work.waiting('local', [talkThreadItem(talkItem(0))]).single;
      await pumpKit(
        tester,
        SizedBox(
          width: 800,
          child: Builder(
            builder: (context) {
              work.configure(context);
              return Column(
                children: [
                  // Now's pane, and the thread's card.
                  desk.card(context, entry).card!,
                  TalkItemAsks(
                    work: work,
                    entries: [entry],
                    all: true,
                    onShowAll: () {},
                    onOpen: (_, _) {},
                  ),
                ],
              );
            },
          ),
        ),
        width: 900,
        height: 1400,
      );
      final merge = find.text('Merge and complete');
      expect(merge, findsNWidgets(2));
      expect(presses, isEmpty);
      await tester.tap(merge.last);
      await tester.pump();
      for (var i = merge.evaluate().length - 1; i >= 0; i--) {
        await tester.tap(merge.at(i), warnIfMissed: false);
        await tester.pump();
      }
      expect(presses, ['merge:wi-0']);
      held.complete();
      await tester.pump();
    });

    testWidgets('an answered or merged item has no card', (tester) async {
      final work = talkWork([talkItem(3)]);
      expect(work.waiting('local', [talkThreadItem(talkItem(3))]), isEmpty);
    });

    testWidgets('the question and the merge are both in the thread', (
      tester,
    ) async {
      await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread(threadItems),
      );
      expect(find.text('Merge and complete'), findsOneWidget);
      expect(
        find.textContaining('Should an old token be kept'),
        findsOneWidget,
      );
    });

    testWidgets('of many, two are drawn until the rest are asked for', (
      tester,
    ) async {
      final items = [for (var i = 0; i < 12; i++) talkItem(i)];
      await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread([for (final i in items) talkThreadItem(i)]),
        items: items,
      );
      expect(find.text('Open item'), findsNWidgets(TalkItemAsks.first));
      expect(find.text('Show 4 more waiting on you'), findsOneWidget);
    });

    testWidgets('a waiting change is a card in its thread', (tester) async {
      final item = talkPlanChangeItem();
      final status = talkPendingStatus(item.id);
      await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread([talkThreadItem(item)]),
        items: [item],
        work: talkWork(
          [item],
          statuses: {('local', item.id): status},
          insideThreadID: 't-1',
          planChangeThreadTitle: (_) => 'Switching accounts',
        ),
      );
      // One card, the one the item's page draws, inside the thread it waits in.
      expect(find.byType(PlanChangeCard), findsOneWidget);
      expect(find.text(planChangeWaitingLabel), findsOneWidget);
      expect(find.text('The first plan missed the cache.'), findsOneWidget);
      expect(find.text('Proposed by Switching accounts'), findsOneWidget);
    });

    testWidgets('approving it there sends one request and clears it from Now', (
      tester,
    ) async {
      var item = talkPlanChangeItem();
      var status = talkPendingStatus(item.id);
      final presses = <String>[];
      late TalkWork work;
      final transport = TalkItemsTransport();

      await pumpKit(
        tester,
        StatefulBuilder(
          builder: (context, setState) {
            work = talkWork(
              [item],
              statuses: {('local', item.id): status},
              presses: presses,
              insideThreadID: 't-1',
              planChangeThreadTitle: (_) => 'Switching accounts',
              onPress: (what) {
                if (!what.startsWith('authorize:${item.id}')) return;
                setState(() {
                  item = talkPlanChangeItem(proposalStatus: 'authorized');
                  status = talkPendingStatus(item.id, pending: false);
                });
              },
            );
            return Column(
              children: [
                Expanded(
                  child: TalkPage(
                    desk: TalkItemsDesk(
                      store: TalkFixtureStore(),
                      clientFor: (_) => BridgeClient(transport),
                      threads: talkItemsList(
                        thread: talkItemsThread([talkThreadItem(item)]),
                      ),
                    ),
                    host: 'local',
                    id: 't-1',
                    now: talkNow,
                    work: work,
                    onOpen: (_) {},
                  ),
                ),
              ],
            );
          },
        ),
        width: 900,
        height: 1200,
      );
      await settle(tester);
      expect(find.byType(PlanChangeCard), findsOneWidget);

      await tester.tap(find.text('Authorize'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Authorize').last);
      await tester.pumpAndSettle();

      expect(presses, ['authorize:${item.id}:amend/wait_safe']);
      // The change is answered, so neither the thread nor Now has it waiting.
      expect(find.byType(PlanChangeCard), findsNothing);
      expect(work.waiting('local', [talkThreadItem(item)]), isEmpty);
    });

    testWidgets('a closed thread draws none', (tester) async {
      await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread(threadItems, state: ThreadState.threadClosed),
      );
      expect(find.text('Merge and complete'), findsNothing);
    });
  });

  group('where the items stand', () {
    testWidgets('a wide window lists them from the bar, each a link', (
      tester,
    ) async {
      final opened = await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread(threadItems),
      );
      await tester.tap(find.text('2 work items'));
      await tester.pumpAndSettle();
      final row = find.descendant(
        of: find.byType(TalkItemList),
        matching: find.text('Sign-in'),
      );
      expect(row, findsOneWidget);
      await tester.tap(row);
      await tester.pumpAndSettle();
      expect(find.byType(TalkItemList), findsNothing);
      expect(opened.single.id, 'wi-1');
    });

    testWidgets('a narrow one has a row at the top', (tester) async {
      await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread(threadItems),
        width: 390,
      );
      expect(
        find.textContaining('2 work items · 1 waiting on you'),
        findsOneWidget,
      );
    });

    test('names what waits on the person first', () {
      final items = [talkItem(0), talkItem(1), talkItem(2)];
      expect(
        talkItemsWords(talkWork(items), 'local', [
          for (final item in items) talkThreadItem(item),
        ]),
        '3 work items · 1 waiting on you',
      );
    });

    test('then what is ready', () {
      final items = [talkItem(0), talkItem(2)];
      expect(
        talkItemsWords(talkWork(items), 'local', [
          for (final item in items) talkThreadItem(item),
        ]),
        '2 work items · 1 ready to merge',
      );
    });

    test('then what runs', () {
      final items = [talkItem(2)];
      expect(
        talkItemsWords(talkWork(items), 'local', [
          talkThreadItem(items.single),
        ]),
        '1 work item · 1 running',
      );
    });

    test('says all done', () {
      final items = [talkItem(3), talkItem(7)];
      expect(
        talkItemsWords(talkWork(items), 'local', [
          for (final item in items) talkThreadItem(item),
        ]),
        '2 work items · all done',
      );
    });

    testWidgets('twelve items take one line at 390', (tester) async {
      final items = [for (var i = 0; i < 12; i++) talkItem(i)];
      await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread([for (final i in items) talkThreadItem(i)]),
        items: items,
        width: 390,
      );
      final row = find.textContaining('12 work items');
      expect(row, findsOneWidget);
      final text = tester.widget<Text>(row);
      expect(text.data, '12 work items · 3 waiting on you');
      expect(text.maxLines, 1);
      expect(text.overflow, TextOverflow.ellipsis);
      expect(tester.takeException(), isNull);
    });

    testWidgets('done is said quietly and the box still works', (tester) async {
      final merged = [talkThreadItem(talkItem(3))];
      await pump(
        tester,
        transport: TalkItemsTransport(),
        thread: talkItemsThread(merged),
        items: [talkItem(3)],
      );
      expect(
        find.text('Every work item has merged or closed.'),
        findsOneWidget,
      );
      expect(find.text('Message Marshal'), findsOneWidget);
      expect(talkStatus(talkItemsThread(merged)), Status.ready);
      expect(talkStatus(talkItemsThread(threadItems)), Status.needsYou);
    });
  });
}

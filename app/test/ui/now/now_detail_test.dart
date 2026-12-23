import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/floor_model.dart'
    show FloorOrderSummary, buildFloorModel;
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show WorkItemView;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_detail.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';

import '../../model/support.dart';
import '../../support/screens.dart' show shellNow;

/// The Now detail pane (Studio redesign D10): the selected entry's ask or
/// cause, its choices, its properties and its latest activity; below
/// `Layout.medium` it opens as a sheet, and *Open full page* opens the item.
void main() {
  FactoryItemStatus statusOf(
    String id, {
    String? waitingOn,
    String? cause,
    DateTime? since,
  }) => FactoryItemStatus(
    itemID: id,
    cause: cause,
    waitingOn: waitingOn,
    waitingSince: (since ?? shellNow).toIso8601String(),
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: shellNow.toIso8601String(),
  );

  inbox.Ask questionAsk() => inbox.Ask(
    host: 'local',
    id: 'q-1',
    kind: inbox.AskKind.question,
    thread: null,
    title: 'Restack the capture branch',
    body:
        'Should the capture branch keep the old shim? The plan names both: '
        'keeping it means two code paths until 0.9; dropping it breaks the '
        'TUI attach on older daemons.',
    actions: const [
      inbox.AskAction('Drop it (recommended)', primary: true),
      inbox.AskAction('Keep the shim'),
      inbox.AskAction('Reply', kind: inbox.AskActionKind.reply),
    ],
    since: shellNow.subtract(const Duration(hours: 6)),
    source: AskSource.factory,
    scope: AskScope.everyone,
  );

  inbox.Ask approvalAsk() => inbox.Ask(
    host: 'local',
    id: 'a-1',
    kind: inbox.AskKind.approval,
    thread: null,
    title: 'git push agent/quiet-capture',
    body:
        'The agent wants to run git push agent/quiet-capture — 3 commits, '
        '+412 −96, checks passed locally.',
    actions: const [
      inbox.AskAction('Approve once', primary: true),
      inbox.AskAction('Deny'),
    ],
    since: shellNow.subtract(const Duration(minutes: 12)),
    source: AskSource.factory,
    scope: AskScope.everyone,
  );

  /// One stopped item's order, with its status, as the Floor's fixture builds
  /// it.
  ({
    List<FactoryItem> items,
    Map<(String, String), FactoryItemStatus> statuses,
    List<FloorOrderSummary> orders,
  })
  stoppedFloor() {
    final item = factoryItem(
      id: 'wo-rebase',
      title: 'Restack after the rebase',
      state: 'needs_input',
      updatedAt: shellNow.subtract(const Duration(hours: 5)),
    );
    final statuses = {
      ('local', 'wo-rebase'): statusOf(
        'wo-rebase',
        waitingOn: 'person',
        cause: 'restack_conflict',
        since: shellNow.subtract(const Duration(hours: 5)),
      ),
    };
    final floor = buildFloorModel(
      items: [(host: 'local', item: item)],
      independentAgents: const [],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      statuses: statuses,
      now: shellNow,
    );
    return (items: [item], statuses: statuses, orders: floor.allOrders);
  }

  Future<void> pump(
    WidgetTester tester,
    Widget home, {
    double width = 1440,
  }) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(EmberApp(brightness: Brightness.light, home: home));
    await tester.pump();
  }

  Finder inDetail(Finder finder) =>
      find.descendant(of: find.byType(NowDetail), matching: finder);

  testWidgets('a question shows every choice', (tester) async {
    final ask = questionAsk();
    await pump(
      tester,
      NowPlace(
        asks: [ask],
        orders: const [],
        statuses: const {},
        now: shellNow,
        host: 'local',
        id: 'q-1',
        onAnswer: (_, _, {reply, answers}) async {},
      ),
    );

    expect(find.byType(NowDetail), findsOneWidget);
    // The question's full text is readable without a click.
    expect(
      inDetail(find.textContaining('Should the capture branch')),
      findsWidgets,
    );
    // Every choice is a button, the primary first.
    final buttons = tester.widgetList<Btn>(inDetail(find.byType(Btn))).toList();
    expect(
      buttons.map((b) => b.label),
      containsAll(['Keep the shim', 'Drop it (recommended)']),
    );
    final firstChoice = buttons.firstWhere(
      (b) => b.label == 'Drop it (recommended)',
    );
    expect(firstChoice.primary, isTrue);
    // The ask takes words, so its Reply action is offered, as the Inbox's is.
    expect(inDetail(find.text('Reply')), findsOneWidget);
    // The pane names the ask once: its title is the header's, not the card's.
    expect(inDetail(find.text('Restack the capture branch')), findsOneWidget);
  });

  testWidgets('an approval shows its command', (tester) async {
    final ask = approvalAsk();
    await pump(
      tester,
      NowPlace(
        asks: [ask],
        orders: const [],
        statuses: const {},
        now: shellNow,
        host: 'local',
        id: 'a-1',
        onAnswer: (_, _, {reply, answers}) async {},
      ),
    );

    final block = tester.widget<OutputBlock>(
      inDetail(find.byType(OutputBlock)),
    );
    expect(block.text, contains('git push agent/quiet-capture'));
    // The approval is one title, in the pane's header, and no second header.
    expect(inDetail(find.textContaining('waiting')), findsNothing);
    expect(inDetail(find.text('Approve once')), findsOneWidget);
    expect(inDetail(find.text('Deny')), findsOneWidget);
  });

  testWidgets('a stopped item shows its WhyBlock', (tester) async {
    final floor = stoppedFloor();
    await pump(
      tester,
      NowPlace(
        asks: const [],
        orders: floor.orders,
        statuses: floor.statuses,
        now: shellNow,
        host: 'local',
        id: 'wo-rebase',
      ),
    );

    expect(find.byType(NowDetail), findsOneWidget);
    expect(inDetail(find.byType(WhyBlock)), findsOneWidget);
    expect(inDetail(find.text('Why it stopped')), findsOneWidget);
  });

  testWidgets("a stopped item's stage names the stage alone", (tester) async {
    final floor = stoppedFloor();
    final item = floor.items.single;
    final view = WorkItemView.of(
      'local',
      item,
      status: floor.statuses[('local', 'wo-rebase')],
      now: shellNow,
    );
    expect(view.stageName, 'Implementing');
    expect(view.stageWords, 'Implementing · Needs you');

    final entry = NowEntry(
      host: 'local',
      id: 'wo-rebase',
      kind: NowGroupKind.stopped,
      title: 'Restack after the rebase',
      sentence: 'Stopped.',
      since: shellNow.subtract(const Duration(hours: 5)),
    );
    await pump(tester, NowDetail(entry: entry, view: view, now: shellNow));

    expect(inDetail(find.text('Implementing')), findsOneWidget);
    expect(inDetail(find.textContaining('Needs you')), findsNothing);
  });

  testWidgets('answering selects the next entry', (tester) async {
    final selected = <NowEntry>[];
    await pump(
      tester,
      NowPlace(
        asks: [approvalAsk(), questionAsk()],
        orders: const [],
        statuses: const {},
        now: shellNow,
        host: 'local',
        id: 'q-1',
        onSelect: selected.add,
        onAnswer: (_, _, {reply, answers}) async {},
      ),
    );

    // q-1 is the older blocking ask, so it sorts first; a-1 is the next.
    await tester.tap(inDetail(find.text('Drop it (recommended)')));
    await tester.pump();
    await tester.pump();

    expect(selected.map((e) => e.id), ['a-1']);
  });

  testWidgets('below medium it covers the list', (tester) async {
    final ask = approvalAsk();
    var closed = 0;
    await pump(
      tester,
      NowPlace(
        asks: [ask],
        orders: const [],
        statuses: const {},
        now: shellNow,
        host: 'local',
        id: 'a-1',
        onAnswer: (_, _, {reply, answers}) async {},
        onClose: () => closed++,
      ),
      width: 900,
    );

    // The pane covers the list with its own fill and close, not a bare sheet.
    expect(find.byType(DetailPane), findsOneWidget);
    await tester.tap(find.byTooltip('Close'));
    expect(closed, 1);
  });

  testWidgets('Open full page goes to the item', (tester) async {
    final ask = approvalAsk();
    final opened = <NowEntry>[];
    await pump(
      tester,
      NowPlace(
        asks: [ask],
        orders: const [],
        statuses: const {},
        now: shellNow,
        host: 'local',
        id: 'a-1',
        onOpenFullPage: opened.add,
        onAnswer: (_, _, {reply, answers}) async {},
      ),
    );

    await tester.tap(inDetail(find.text('Open full page ↗')));
    await tester.pump();

    expect(opened.map((e) => e.id), ['a-1']);
  });
}

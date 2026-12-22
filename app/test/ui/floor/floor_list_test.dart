import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart' show Container;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/client/preference_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/floor_seen_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

/// The Floor's attention list (floor-attention D1, D3, D4, D9, D10): the rows,
/// the three groupings, the folds and the one health line.
void main() {
  // The morning of 12 December, 09:35: four items stopped overnight and the
  // person looked about eight hours later.
  final now = DateTime.utc(2026, 12, 12, 9, 35);

  /// A work item a person must answer: it waited on a question since 03:35.
  FactoryItem answeredQuestion() => factoryItem(
    id: 'wo-answer',
    title: 'Restack the capture branch',
    state: 'needs_input',
    project: '/home/u/marshal',
    decision: FactoryDecision.fromJson({
      'id': 'dec-answer',
      'kind': 'question',
      'question': 'Should the capture branch keep the old shim?',
      'reason': '',
      'effectId': '',
      'createdAt': '2026-12-12T03:35:00Z',
    }),
  );

  /// A restack whose outcome the factory could not read: a lost span.
  FactoryItem uncertainRestack() => factoryItem(
    id: 'wo-lost',
    title: 'Restack after the rebase',
    state: 'needs_input',
    project: '/home/u/marshal',
    decision: FactoryDecision.fromJson({
      'id': 'dec-lost',
      'kind': 'recovery',
      'question': '',
      'reason': 'factory effect outcome uncertain: restack',
      'effectId': 'restack-2',
      'createdAt': '2026-12-12T04:55:00Z',
    }),
  );

  /// A queued chain: nothing starts until the answered question clears.
  FactoryItem queuedBehind(String id, String title) => factoryItem(
    id: id,
    title: title,
    state: 'queued',
    project: '/home/u/marshal',
    needs: const ['wo-answer'],
  );

  /// An item today merged, at 08:10.
  FactoryItem mergedAt(String id, String title) {
    final json = factoryItem(
      id: id,
      title: title,
      state: 'closed',
      project: '/home/u/marshal',
      updatedAt: DateTime.utc(2026, 12, 12, 8, 10),
    ).toJson();
    json['prs'] = [
      {
        'number': 290,
        'url': 'https://forge.test/o/r/pull/290',
        'nodeId': 'node-290',
        'headRef': 'factory/$id',
        'baseRef': 'main',
        'headSha': 'sha290',
        'baseSha': 'sha289',
        'state': 'merged',
        'draft': false,
      },
    ];
    return FactoryItem.fromJson(json);
  }

  FloorModel floor(
    List<FactoryItem> items, {
    // No lanes: a lane's slot repeats its item's title, and these tests are
    // about the rows.
    int lanes = 0,
    int held = 0,
    String queueHost = 'strix',
    Map<(String, String), FactoryItemStatus> statuses = const {},
  }) => buildFloorModel(
    items: [for (final item in items) (host: 'strix', item: item)],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: 'strix',
        reach: HostReach.live,
        lastContact: now,
        threads: items.length,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
    lanes: lanes,
    held: held,
    queueHost: queueHost,
    statuses: statuses,
    // The pinned clock: today's merges are measured against it.
    now: now,
  );

  /// The four shapes of 12 December, as the bridge's statuses name them.
  Map<(String, String), FactoryItemStatus> decemberStatuses() => {
    ('strix', 'wo-answer'): factoryStatusOf(
      'wo-answer',
      waitingOn: 'person',
      since: DateTime.utc(2026, 12, 12, 3, 35),
    ),
    ('strix', 'wo-lost'): factoryStatusOf(
      'wo-lost',
      waitingOn: 'person',
      since: DateTime.utc(2026, 12, 12, 4, 55),
    ),
    ('strix', 'wo-chain'): factoryStatusOf(
      'wo-chain',
      waitingOn: 'need',
      since: DateTime.utc(2026, 12, 12, 5, 10),
    ),
    ('strix', 'wo-merged'): factoryStatusOf('wo-merged', waitingOn: 'none'),
  };

  Widget screen(
    FloorModel model, {
    Map<(String, String), FactoryItemStatus> statuses = const {},
    FloorGrouping grouping = FloorGrouping.waitingOn,
    List<FloorUnreadableRow> unreadable = const [],
    Map<String, bool>? foldOverrides,
    FloorHealthLine health = const FloorHealthLine(
      scheduler: 'running',
      lostNow: 0,
      lanesBusy: 1,
      lanes: 4,
      lostRecent: Duration.zero,
    ),
    StateKind? state,
    String? stateDetail,
    void Function(FloorListRow row)? onOpen,
    void Function(String host, String id)? onSelectOrder,
    void Function(FloorGrouping grouping)? onGrouping,
    void Function(Map<String, bool> overrides)? onFolded,
  }) => FloorScreen(
    model: model,
    now: now,
    groups: floorListGroups(
      model.allOrders,
      statuses,
      grouping,
      now,
      unreadable: unreadable,
    ),
    grouping: grouping,
    foldOverrides: foldOverrides,
    health: health,
    state: state,
    stateDetail: stateDetail,
    onSelectOrder: onSelectOrder,
    onGrouping: onGrouping,
    onFolded: onFolded,
    onAttachTui: (_) {},
  );

  testWidgets('the you group comes first and its rows act', (tester) async {
    final model = floor([
      answeredQuestion(),
      uncertainRestack(),
      mergedAt('wo-merged', 'Merged overnight'),
    ]);

    await pumpKit(
      tester,
      screen(model, statuses: decemberStatuses()),
      width: 1440,
      height: 900,
    );

    // Waiting on you is the first group: what needs the person leads the page.
    expect(find.text('Waiting on you'), findsOneWidget);
    expect(
      tester.getTopLeft(find.text('Waiting on you')).dy,
      lessThan(tester.getTopLeft(find.text('Merged today')).dy),
    );

    // The longest wait comes first inside it (03:35 before 04:55). The finder
    // is scoped to the list: the docked inspector names the same item.
    double rowTop(String title) => tester
        .getTopLeft(
          find.descendant(
            of: find.byType(FloorList),
            matching: find.text(title),
          ),
        )
        .dy;
    expect(
      rowTop('Restack the capture branch'),
      lessThan(rowTop('Restack after the rebase')),
    );

    // Each row carries its one action, and the ages are in the rows.
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.widgetWithText(Btn, 'Answer'),
      ),
      findsOneWidget,
    );
    expect(find.text('6h'), findsOneWidget);
    expect(find.text('4h 40m'), findsOneWidget);
  });

  testWidgets('desktop rows align their progress and actions', (tester) async {
    final model = floor([answeredQuestion(), uncertainRestack()]);
    final statuses = {
      ('strix', 'wo-answer'): factoryStatusOf(
        'wo-answer',
        waitingOn: 'person',
        since: DateTime.utc(2026, 12, 12, 3),
      ),
      ('strix', 'wo-lost'): factoryStatusOf('wo-lost', waitingOn: 'person'),
    };
    await pumpKit(
      tester,
      screen(model, statuses: statuses),
      width: 1440,
      height: 900,
    );
    final strips = find.descendant(
      of: find.byType(FloorList),
      matching: find.byType(StageStrip),
    );
    expect(strips, findsNWidgets(2));
    expect(
      tester.getTopLeft(strips.first).dx,
      closeTo(tester.getTopLeft(strips.last).dx, 0.01),
    );
    final list = find.byType(FloorList);
    final dots = tester.widgetList<Dot>(
      find.descendant(of: list, matching: find.byType(Dot)),
    );
    expect(dots.where((dot) => dot.tooltip == 'Waiting on you'), hasLength(2));
    expect(
      find.descendant(of: list, matching: find.text('Needs you')),
      findsNothing,
    );
  });

  testWidgets('a ready item sits above Waiting on you and opens its ask', (
    tester,
  ) async {
    final ready = factoryItem(
      id: 'wo-ready',
      title: 'Add the capture mode',
      state: 'ready',
      project: '/home/u/marshal',
    );
    final model = floor([answeredQuestion(), ready]);
    final selected = <String>[];
    final statuses = {
      ...decemberStatuses(),
      ('strix', 'wo-ready'): factoryStatusOf(
        'wo-ready',
        waitingOn: 'person',
        since: DateTime.utc(2026, 12, 12, 8, 35),
      ),
    };

    await pumpKit(
      tester,
      screen(
        model,
        statuses: statuses,
        onSelectOrder: (host, id) => selected.add(id),
      ),
      width: 1440,
      height: 900,
    );

    // The heading, and the row's own Now line under it.
    final list = find.byType(FloorList);
    final readyText = find.descendant(
      of: list,
      matching: find.text('Ready to merge'),
    );
    expect(readyText, findsNWidgets(2));
    expect(
      tester.getTopLeft(readyText.first).dy,
      lessThan(tester.getTopLeft(find.text('Waiting on you')).dy),
    );

    // The row's button is the finish ask's own primary action, and — like
    // every person row — it only opens the item (D3).
    final button = find.descendant(
      of: list,
      matching: find.widgetWithText(Btn, 'Complete'),
    );
    expect(button, findsOneWidget);
    await tester.tap(button);
    await tester.pump();
    expect(selected, ['wo-ready']);
  });

  testWidgets('the action button opens the item and answers nothing', (
    tester,
  ) async {
    final model = floor([answeredQuestion()]);
    final selected = <String>[];

    // The fixture holds one item, and the list draws it once.
    expect(model.allOrders, hasLength(1));

    await pumpKit(
      tester,
      screen(
        model,
        statuses: decemberStatuses(),
        onSelectOrder: (host, id) => selected.add(id),
      ),
      width: 1440,
      height: 900,
    );

    // The row's one button opens the item at its ask; it never answers from
    // the row (D3: the AskCard stays the only way an ask is shown). The
    // docked inspector is not the row: this finder is scoped to the list.
    await tester.tap(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.widgetWithText(Btn, 'Answer'),
      ),
    );
    await tester.pump();

    expect(selected, ['wo-answer']);
    // The list itself never draws an ask: the AskCard belongs to the inspector
    // the row opened, not to the row (D3).
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.byType(AskCard),
      ),
      findsNothing,
    );
  });

  testWidgets('an unreadable item is one row that copies its error', (
    tester,
  ) async {
    String? clipboard;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') {
            clipboard = (call.arguments as Map)['text'] as String?;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, null);
    });

    final model = floor([
      factoryItem(
        id: 'wo-working',
        title: 'A running item',
        state: 'implementing',
        project: '/home/u/marshal',
      ),
    ]);
    const unreadable = [
      FloorUnreadableRow(
        host: 'strix',
        id: 'wo-bad',
        title: 'Legacy approval',
        error: "type 'Null' is not a subtype of type 'String'",
      ),
    ];

    await pumpKit(
      tester,
      screen(
        model,
        statuses: {
          ('strix', 'wo-working'): factoryStatusOf(
            'wo-working',
            waitingOn: 'worker',
          ),
        },
        unreadable: unreadable,
      ),
      width: 1440,
      height: 900,
    );

    // The bad item is one row in Waiting on you, not the whole Floor lost.
    expect(find.text('Waiting on you'), findsOneWidget);
    final list = find.byType(FloorList);
    expect(
      find.descendant(
        of: list,
        matching: find.text("This item can't be read by this Studio"),
      ),
      findsOneWidget,
    );
    expect(
      find.descendant(of: list, matching: find.text('wo-bad')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: list, matching: find.text('Legacy approval')),
      findsOneWidget,
    );

    // It is not counted as an item that needs a decision.
    expect(tester.widget<TopBar>(find.byType(TopBar)).subtitle, '1 running');

    final copy = find.descendant(
      of: list,
      matching: find.widgetWithText(Btn, 'Copy details'),
    );
    expect(copy, findsOneWidget);
    await tester.tap(copy);
    await tester.pump();
    expect(clipboard, "type 'Null' is not a subtype of type 'String'");
  });

  testWidgets('a folded group shows its count and no rows', (tester) async {
    final model = floor([
      answeredQuestion(),
      queuedBehind('wo-chain', 'Chained plan'),
    ]);

    await pumpKit(
      tester,
      screen(model, statuses: decemberStatuses()),
      width: 1440,
      height: 900,
    );

    // Queued folds by default at every width (D10): its heading keeps the
    // count and its row is not drawn.
    expect(find.text('Queued'), findsOneWidget);
    // The count is the heading's own — scoped to it, so this cannot pass on
    // some other "1" elsewhere on the screen.
    final heading = find
        .ancestor(of: find.text('Queued'), matching: find.byType(Surface))
        .first;
    expect(
      find.descendant(of: heading, matching: find.text('1')),
      findsOneWidget,
    );
    expect(find.text('Chained plan'), findsNothing);

    await tester.tap(find.text('Queued'));
    await tester.pump();

    expect(find.text('Chained plan'), findsOneWidget);
  });

  testWidgets('the grouping is remembered', (tester) async {
    final model = floor([answeredQuestion()]);
    final chosen = <FloorGrouping>[];
    // The device's own store, as `main.dart` hands the shell's two closures.
    // The screen never reaches the client lane itself (`ui/` may not import
    // it), so the test keeps what the screen reports and reads it back through
    // the same keys and helpers the shell uses.
    final store = _MemoryPreferences();

    await pumpKit(
      tester,
      screen(model, statuses: decemberStatuses(), onGrouping: chosen.add),
      width: 1440,
      height: 900,
    );

    // The dropdown opens on the current grouping, and choosing one regroups.
    await tester.tap(find.text('Waiting on \u25BE'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Programme'));
    await tester.pumpAndSettle();

    // The screen hands the choice to its caller, which keeps it in the store.
    expect(chosen, [FloorGrouping.programme]);
    store.write(floorGroupingPreference, chosen.single.name);

    // A reload opens on what the store kept, and the chosen option is drawn as
    // the choice — `selected`, not the screen's one primary action.
    final reopened = floorGroupingOf(store.read(floorGroupingPreference));
    expect(reopened, FloorGrouping.programme);

    await pumpKit(
      tester,
      screen(model, statuses: decemberStatuses(), grouping: reopened),
      width: 1440,
      height: 900,
    );
    expect(find.text('Programme \u25BE'), findsOneWidget);
    expect(find.text('Waiting on \u25BE'), findsNothing);
  });

  testWidgets('a folding choice is kept, and the other groups keep their '
      'default', (tester) async {
    final model = floor([
      answeredQuestion(),
      queuedBehind('wo-chain', 'Chained plan'),
      mergedAt('wo-merged', 'Merged overnight'),
    ]);
    final store = _MemoryPreferences();
    final reported = <Map<String, bool>>[];

    await pumpKit(
      tester,
      screen(
        model,
        statuses: decemberStatuses(),
        onFolded: (overrides) {
          reported.add(overrides);
          // What the shell does with it, under the same key.
          store.write(floorFoldedPreference, floorFoldedValue(overrides));
        },
      ),
      width: 1440,
      height: 900,
    );

    // Queued and Merged fold by default at every width (D10).
    expect(find.text('Chained plan'), findsNothing);

    // Opening Queued records a choice about Queued alone: it does not save
    // "everything is open", so Merged stays folded.
    await tester.tap(find.text('Queued'));
    await tester.pump();

    expect(find.text('Chained plan'), findsOneWidget);
    expect(reported, [
      {'queued': false},
    ]);

    // The stored choice reads back, and the untouched group still takes its
    // default: a tap never freezes the rest of the list.
    final overrides = floorFoldedOf(store.read(floorFoldedPreference));
    expect(overrides, {'queued': false});
    final groups = floorListGroups(
      model.allOrders,
      decemberStatuses(),
      FloorGrouping.waitingOn,
      now,
    );
    final folded = resolvedFloorFolded(
      groups,
      narrow: false,
      overrides: overrides,
    );
    expect(folded, contains(floorMergedGroupKey));
    expect(folded, isNot(contains(floorQueuedGroupKey)));
  });

  testWidgets('a grouping change keeps the defaults of the new grouping', (
    tester,
  ) async {
    // The failure this guards: after one tap, the stored set used to hold only
    // Waiting-on keys, so switching to Stage opened its Queued and Merged
    // groups even though both fold by default (D10).
    final model = floor([
      answeredQuestion(),
      queuedBehind('wo-chain', 'Chained plan'),
      mergedAt('wo-merged', 'Merged overnight'),
    ]);

    await pumpKit(
      tester,
      screen(
        model,
        statuses: decemberStatuses(),
        grouping: FloorGrouping.stage,
        foldOverrides: const {'you': false},
      ),
      width: 1440,
      height: 900,
    );

    // Stage's own groups fold by default, whatever a person chose elsewhere.
    expect(find.text('Chained plan'), findsNothing);
    expect(find.text('Merged overnight'), findsNothing);
  });

  testWidgets('the narrow Workers group folds on its heading, and stays '
      'folded', (tester) async {
    // The rack is the narrow list's last group (D10), and its key belongs to
    // the list rather than to the model's groups. Resolving only the model's
    // groups stored the tap and never read it back, so the heading was a
    // 44-tall target that did nothing.
    final model = floor([answeredQuestion()], lanes: 2, held: 1);
    final reported = <Map<String, bool>>[];
    final store = _MemoryPreferences();

    await pumpKit(
      tester,
      screen(
        model,
        statuses: decemberStatuses(),
        onFolded: (overrides) {
          reported.add(overrides);
          // What the shell does with it, under the same key.
          store.write(floorFoldedPreference, floorFoldedValue(overrides));
        },
      ),
      width: 390,
      height: 900,
    );

    // Below `Layout.narrow` the rack is a group of the list, and it starts
    // open: it folds by no default.
    expect(find.byType(WorkerRack), findsOneWidget);

    // The group's heading and the rack's own line both say Workers; the
    // heading is the first.
    await tester.ensureVisible(find.text('Workers').first);
    await tester.pump();
    await tester.tap(find.text('Workers').first);
    await tester.pump();

    expect(find.byType(WorkerRack), findsNothing);
    expect(reported.last, {'workers': true});

    // The choice reads back, so a reload keeps the rack folded.
    final overrides = floorFoldedOf(store.read(floorFoldedPreference));
    expect(overrides, {'workers': true});
    expect(
      resolvedFloorFolded(
        floorListGroups(
          model.allOrders,
          decemberStatuses(),
          FloorGrouping.waitingOn,
          now,
        ),
        narrow: true,
        overrides: overrides,
        extraKeys: const {floorWorkersGroupKey},
      ),
      contains(floorWorkersGroupKey),
    );
  });

  testWidgets('narrow rows are cards with a 44-tall action', (tester) async {
    final model = floor([answeredQuestion(), mergedAt('wo-merged', 'Merged')]);

    await pumpKit(
      tester,
      screen(model, statuses: decemberStatuses()),
      width: 390,
      height: 900,
    );

    final action = find.widgetWithText(Btn, 'Answer');
    expect(action, findsOneWidget);
    // The drawn button, not the tap area `Press` grows around it: a 28-tall
    // control inside a 44-tall wrapper is exactly the bug this pins (D10).
    // The button's box is what is measured — its border sits inside it, so its
    // own child is 2 short of the 44 it draws.
    final drawn = find
        .descendant(of: action, matching: find.byType(Container))
        .first;
    expect(tester.getSize(drawn).height, Sizes.touch);
    // Full width means as wide as the card's own content: the stage strip is
    // the sibling that already fills it, so the two measure the same.
    expect(
      tester.getSize(drawn).width,
      tester.getSize(find.byType(Segments).first).width,
    );

    // The card is full width: measured on the Surface the button sits in, not
    // on the screen's own root Surface.
    final card = find
        .ancestor(of: action, matching: find.byType(Surface))
        .first;
    expect(
      tester.getSize(card).width,
      greaterThan(tester.getSize(drawn).width),
    );
  });

  testWidgets('the health line is present on an empty floor and on a failed '
      'read', (tester) async {
    const health = FloorHealthLine(
      scheduler: 'stopped',
      lostNow: 2,
      lanesBusy: 0,
      lanes: 4,
      lostRecent: Duration.zero,
    );

    // An empty floor: nothing to list, and still the one thing a person wants
    // to know — whether the factory is running (D9).
    await pumpKit(
      tester,
      screen(floor(const []), statuses: const {}, health: health),
      width: 1440,
      height: 900,
    );
    expect(find.text('Stopped'), findsOneWidget);
    expect(find.text('Lost now 2'), findsOneWidget);

    // A read that failed: the state replaces the content, not the health line.
    for (final state in [
      StateKind.loading,
      StateKind.error,
      StateKind.unavailable,
      StateKind.unauthorized,
    ]) {
      await pumpKit(
        tester,
        screen(
          floor(const []),
          statuses: const {},
          health: health,
          state: state,
        ),
        width: 390,
        height: 900,
      );
      expect(
        find.text('Stopped'),
        findsOneWidget,
        reason: 'the health line is missing in the $state state',
      );
    }
  });

  testWidgets('the health line shows lanes and lost now', (tester) async {
    final model = floor([answeredQuestion(), uncertainRestack()]);

    await pumpKit(
      tester,
      screen(
        model,
        statuses: decemberStatuses(),
        health: const FloorHealthLine(
          scheduler: 'stopped',
          lostNow: 1,
          lanesBusy: 2,
          lanes: 4,
          lostRecent: Duration.zero,
        ),
      ),
      width: 1440,
      height: 900,
    );

    // Always present (D9): the scheduler, the lanes in use and lost items.
    expect(find.text('Stopped'), findsOneWidget);
    expect(find.text('Lanes 2 of 4'), findsOneWidget);
    expect(find.text('Lost now 1'), findsOneWidget);
    // No timeline has been read, so no lost time is claimed (task 2).
    expect(find.textContaining('Lost in 12h'), findsNothing);
    // Nothing was said about idle slots, so none is named (idle-slot backfill
    // D3).
    expect(find.textContaining('Idle slots'), findsNothing);
  });

  testWidgets('the health line names idle slots when capacity is unused', (
    tester,
  ) async {
    final model = floor([answeredQuestion()]);

    await pumpKit(
      tester,
      screen(
        model,
        statuses: decemberStatuses(),
        health: const FloorHealthLine(
          scheduler: 'running',
          lostNow: 0,
          lanesBusy: 1,
          lanes: 4,
          idleSlots: 3,
          lostRecent: Duration.zero,
        ),
      ),
      width: 1440,
      height: 900,
    );

    // Capacity free with nothing eligible to take it (D3): the line says how
    // many agent slots sit idle.
    expect(find.text('Running'), findsOneWidget);
    expect(find.text('Lanes 1 of 4'), findsOneWidget);
    expect(find.text('Idle slots: 3'), findsOneWidget);
    // Nothing lost is no fact worth a place on the line.
    expect(find.text('Lost now 0'), findsNothing);
  });

  testWidgets('floorHealthLine carries the queue\'s idle slots', (
    tester,
  ) async {
    final line = floorHealthLine(
      scheduler: 'running',
      lanes: 4,
      held: 1,
      idleSlots: 3,
    );
    expect(line.idleSlots, 3);
    expect(line.lanesBusy, 1);
    expect(line.lanes, 4);
  });

  testWidgets('a forge-failing item sits in waiting on checks', (tester) async {
    final model = floor([
      factoryItem(
        id: 'wo-forge',
        title: 'Waiting on the forge',
        state: 'checking',
        project: '/home/u/marshal',
      ),
    ]);

    await pumpKit(
      tester,
      screen(
        model,
        statuses: {
          ('strix', 'wo-forge'): factoryStatusOf(
            'wo-forge',
            waitingOn: 'forge',
          ),
        },
      ),
      width: 1440,
      height: 900,
    );

    // D3 puts a forge the factory cannot read in Waiting on checks, and says
    // so in the row rather than claiming the checks are pending.
    expect(find.text('Waiting on checks'), findsOneWidget);
    expect(
      find.text("GitHub can't be read; the factory retries"),
      findsOneWidget,
    );
  });

  testWidgets('items without a submission group as other work items', (
    tester,
  ) async {
    final model = floor([answeredQuestion()]);

    await pumpKit(
      tester,
      screen(
        model,
        statuses: decemberStatuses(),
        grouping: FloorGrouping.programme,
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('Other work items'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Restack the capture branch'),
      ),
      findsOneWidget,
    );
  });

  testWidgets('notable priorities draw a quiet pill and normal stays silent', (
    tester,
  ) async {
    final plain = factoryItem(
      id: 'wo-plain',
      title: 'Normal work',
      state: 'queued',
      project: '/home/u/marshal',
    );
    final urgent = factoryItem(
      id: 'wo-urgent',
      title: 'Urgent work',
      state: 'queued',
      project: '/home/u/marshal',
    );
    final inherited = factoryItem(
      id: 'wo-inherited',
      title: 'Inherited work',
      state: 'queued',
      project: '/home/u/marshal',
    );
    final low = factoryItem(
      id: 'wo-low',
      title: 'Low work',
      state: 'queued',
      project: '/home/u/marshal',
    );
    final statuses = {
      ('strix', 'wo-plain'): factoryStatusOf(
        'wo-plain',
        waitingOn: 'need',
        since: DateTime.utc(2026, 12, 12, 5),
        priority: 'normal',
        effectivePriority: 'normal',
      ),
      ('strix', 'wo-urgent'): factoryStatusOf(
        'wo-urgent',
        waitingOn: 'need',
        since: DateTime.utc(2026, 12, 12, 5),
        priority: 'urgent',
        effectivePriority: 'urgent',
      ),
      ('strix', 'wo-inherited'): factoryStatusOf(
        'wo-inherited',
        waitingOn: 'need',
        since: DateTime.utc(2026, 12, 12, 5),
        priority: 'normal',
        effectivePriority: 'high',
        inheritedFrom: 'wo-urgent',
      ),
      ('strix', 'wo-low'): factoryStatusOf(
        'wo-low',
        waitingOn: 'need',
        since: DateTime.utc(2026, 12, 12, 5),
        priority: 'low',
        effectivePriority: 'low',
      ),
    };
    final model = floor([plain, urgent, inherited, low], statuses: statuses);

    await pumpKit(
      tester,
      screen(model, statuses: statuses, foldOverrides: const {'queued': false}),
      width: 1440,
      height: 900,
    );

    // The quiet chip appears beside the title of notable rows only.
    final list = find.byType(FloorList);
    expect(
      find.descendant(of: list, matching: find.text('Urgent')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: list, matching: find.text('High · inherited')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: list, matching: find.text('Low')),
      findsOneWidget,
    );
    // Normal stays silent: no chip carries the word "Normal" in the list.
    expect(
      find.descendant(of: list, matching: find.text('Normal')),
      findsNothing,
    );
  });

  group('the Moved pill', () {
    const mark = MovedMark(
      label: 'Moved · 3m ago',
      tooltip: 'Stage: Implement → Checks',
    );

    Widget listOf(
      FloorModel model, {
      Map<(String, String), FactoryItemStatus> statuses = const {},
      MovedMark? Function(FloorListRow row)? moved,
    }) => FloorList(
      groups: floorGroupsOf(model, now, statuses: statuses),
      grouping: FloorGrouping.waitingOn,
      folded: const {},
      onOpen: (_) {},
      onAct: (_) {},
      onGrouping: (_) {},
      onToggleGroup: (_) {},
      moved: moved,
    );

    testWidgets('the narrow card draws Moved and its tooltip', (tester) async {
      final model = floor([answeredQuestion()], statuses: decemberStatuses());
      await pumpKit(
        tester,
        listOf(model, statuses: decemberStatuses(), moved: (_) => mark),
        width: 390,
        height: 900,
      );

      final pill = find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Moved · 3m ago'),
      );
      expect(pill, findsOneWidget);
      final tip = find.ancestor(of: pill, matching: find.byType(Tip));
      expect(
        tester.widget<Tip>(tip).message,
        contains('Stage: Implement → Checks'),
      );
      // The 390 card still fits its action button beside the mark.
      expect(tester.takeException(), isNull);
      expect(
        find.descendant(
          of: find.byType(FloorList),
          matching: find.widgetWithText(Btn, 'Answer'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('the wide line draws Moved and its tooltip', (tester) async {
      final model = floor([answeredQuestion()], statuses: decemberStatuses());
      await pumpKit(
        tester,
        listOf(model, statuses: decemberStatuses(), moved: (_) => mark),
        width: 1200,
        height: 900,
      );

      final pill = find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Moved · 3m ago'),
      );
      expect(pill, findsOneWidget);
      final tip = find.ancestor(of: pill, matching: find.byType(Tip));
      expect(
        tester.widget<Tip>(tip).message,
        contains('Stage: Implement → Checks'),
      );
    });

    testWidgets('a row whose moved returns null draws no pill', (tester) async {
      final model = floor([answeredQuestion()], statuses: decemberStatuses());
      await pumpKit(
        tester,
        listOf(model, statuses: decemberStatuses(), moved: (_) => null),
        width: 1200,
        height: 900,
      );
      expect(
        find.descendant(
          of: find.byType(FloorList),
          matching: find.textContaining('Moved'),
        ),
        findsNothing,
      );
    });

    testWidgets('moved absent draws no pill', (tester) async {
      final model = floor([answeredQuestion()], statuses: decemberStatuses());
      await pumpKit(
        tester,
        listOf(model, statuses: decemberStatuses()),
        width: 1200,
        height: 900,
      );
      expect(
        find.descendant(
          of: find.byType(FloorList),
          matching: find.textContaining('Moved'),
        ),
        findsNothing,
      );
    });
  });
}

/// The device's preference store, in memory: `main.dart` gives the shell
/// `store.read` and `store.write`, so a test that proves a choice is kept does
/// what the shell does rather than inventing a second path.
class _MemoryPreferences implements PreferenceStore {
  final Map<String, String> _values = {};

  @override
  String? read(String key) => _values[key];

  @override
  void write(String key, String value) => _values[key] = value;
}

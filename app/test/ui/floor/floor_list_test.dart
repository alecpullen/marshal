import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/client/preference_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/floor_seen_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/stack_merge.dart';
import 'package:marshal_app/src/model/work_item_outline.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart' show Press;

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';
import '../../support/outline.dart';

/// The Floor's attention list (floor-attention D1, D3, D4, D9, D10): the rows,
/// the groups, the folds and the one health line.
/// The dot of a row that moved: the tip that says so.
final movedDot = find.descendant(
  of: find.byType(FloorList),
  matching: find.byWidgetPredicate(
    (widget) => widget is Tip && widget.message.startsWith('Moved'),
  ),
);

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
    OutlineReader? outlines,
    void Function(FloorListRow row)? onOpen,
    void Function(String host, String id)? onSelectOrder,
    void Function(Map<String, bool> overrides)? onFolded,
  }) => FloorScreen(
    model: model,
    now: now,
    outlines: outlines,
    groups: floorListGroups(
      model.allOrders,
      statuses,
      grouping,
      now,
      unreadable: unreadable,
    ),
    foldOverrides: foldOverrides,
    health: health,
    state: state,
    stateDetail: stateDetail,
    onSelectOrder: onSelectOrder,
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
    expect(find.text('Needs you'), findsOneWidget);
    expect(
      tester.getTopLeft(find.text('Needs you')).dy,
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

  testWidgets("the phone's groups are the wide list's", (tester) async {
    final model = floor([
      answeredQuestion(),
      factoryItem(
        id: 'wo-work',
        title: 'Implement the capture',
        state: 'implementing',
        project: '/home/u/marshal',
      ),
      factoryItem(
        id: 'wo-ready',
        title: 'Add the capture mode',
        state: 'ready',
        project: '/home/u/marshal',
      ),
      queuedBehind('wo-queued', 'Queued behind the question'),
      mergedAt('wo-merged', 'Merged overnight'),
    ]);
    final statuses = {
      ('strix', 'wo-answer'): factoryStatusOf('wo-answer', waitingOn: 'person'),
      ('strix', 'wo-work'): factoryStatusOf('wo-work', waitingOn: 'worker'),
      ('strix', 'wo-ready'): factoryStatusOf('wo-ready', waitingOn: 'person'),
      ('strix', 'wo-queued'): factoryStatusOf('wo-queued', waitingOn: 'need'),
      ('strix', 'wo-merged'): factoryStatusOf('wo-merged', waitingOn: 'none'),
    };
    await pumpKit(
      tester,
      screen(model, statuses: statuses),
      width: 390,
      height: 1400,
    );

    // The phone's list speaks the wide list's words (W1).
    expect(find.text('Needs you'), findsOneWidget);
    expect(find.text('Running'), findsWidgets);
    expect(find.text('Ready to merge'), findsWidgets);
    expect(find.text('Queued'), findsOneWidget);
    expect(find.text('Merged today'), findsOneWidget);
    expect(find.text('Waiting on you'), findsNothing);
    expect(find.text('Agents working'), findsNothing);
    expect(find.text('Waiting on checks'), findsNothing);
  });

  testWidgets('a stopped item is under Stopped on the phone', (tester) async {
    final model = floor([answeredQuestion()]);
    final statuses = {
      ('strix', 'wo-answer'): factoryStatusOf(
        'wo-answer',
        waitingOn: 'person',
        cause: 'worker_failed',
      ),
    };
    await pumpKit(
      tester,
      screen(model, statuses: statuses),
      width: 390,
      height: 900,
    );

    expect(find.text('Stopped'), findsOneWidget);
    expect(find.text('Needs you'), findsNothing);
    expect(
      tester.getTopLeft(find.text('Stopped')).dy,
      lessThan(tester.getTopLeft(find.text('Restack the capture branch')).dy),
    );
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
    // Each row draws its stage as the kit's marker, and an age at its right.
    final markers = find.descendant(
      of: find.byType(FloorList),
      matching: find.byType(StageMarker),
    );
    expect(markers, findsNWidgets(2));
    final list = find.byType(FloorList);
    final dots = tester.widgetList<Dot>(
      find.descendant(of: list, matching: find.byType(Dot)),
    );
    expect(dots.where((dot) => dot.tooltip == 'Needs you'), hasLength(2));
    expect(
      find.descendant(of: list, matching: find.text('Waiting on you')),
      findsNothing,
    );
  });

  testWidgets(
    'what waits on you sits above a ready item, which opens its ask',
    (tester) async {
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
        tester.getTopLeft(find.text('Needs you')).dy,
        lessThan(tester.getTopLeft(readyText.first).dy),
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
    },
  );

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
    expect(find.text('Needs you'), findsOneWidget);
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
      screen(
        model,
        statuses: decemberStatuses(),
        foldOverrides: const {'queued': true},
      ),
      width: 1440,
      height: 900,
    );

    // A folded Queued keeps its count in the heading and draws no rows.
    expect(find.text('Queued'), findsOneWidget);
    // The count is the heading's own — scoped to it, so this cannot pass on
    // some other "1" elsewhere on the screen.
    final heading = find
        .ancestor(of: find.text('Queued'), matching: find.byType(Press))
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

    // Queued is open by default; Merged today folds at every width (D10).
    expect(find.text('Chained plan'), findsOneWidget);
    expect(find.text('Merged overnight'), findsNothing);

    // Folding Queued records a choice about Queued alone.
    await tester.tap(find.text('Queued'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    expect(find.text('Chained plan'), findsNothing);
    expect(reported, [
      {'queued': true},
    ]);

    // The stored choice reads back, and the untouched group still takes its
    // default: a tap never freezes the rest of the list.
    final overrides = floorFoldedOf(store.read(floorFoldedPreference));
    expect(overrides, {'queued': true});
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
    expect(folded, containsAll([floorMergedGroupKey, floorQueuedGroupKey]));
  });

  testWidgets('a narrow box has one Workers heading, under the list', (
    tester,
  ) async {
    final model = floor([answeredQuestion()], lanes: 2, held: 1);
    await pumpKit(
      tester,
      SizedBox(width: 700, child: screen(model, statuses: decemberStatuses())),
      width: 1440,
      height: 900,
    );

    expect(find.byType(WorkerRack), findsOneWidget);
    expect(find.text('Workers'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Workers'),
      ),
      findsNothing,
    );
  });

  testWidgets('narrow rows are WorkRows with the action under the sentence', (
    tester,
  ) async {
    final model = floor([answeredQuestion(), mergedAt('wo-merged', 'Merged')]);

    await pumpKit(
      tester,
      screen(model, statuses: decemberStatuses()),
      width: 390,
      height: 900,
    );

    // Below `Layout.narrow` the row is the narrow form (D16): the action sits
    // under the sentence, and the stage marker is dropped.
    final row = tester.widget<WorkRow>(find.byType(WorkRow).first);
    expect(row.form, WorkRowForm.narrow);
    final action = find.widgetWithText(Btn, 'Answer');
    expect(action, findsOneWidget);
    expect(
      tester.getTopLeft(action).dy,
      greaterThan(tester.getBottomLeft(find.text(row.sentence)).dy - 1),
    );
    expect(find.byType(StageMarker), findsNothing);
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

  testWidgets('the health line shows lost now and is quiet about free lanes', (
    tester,
  ) async {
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

    // Always present (D9): the scheduler and lost items, but a free lane is
    // not a fact worth a place on the line (Q4).
    expect(find.text('Stopped'), findsOneWidget);
    expect(find.text('Lost now 1'), findsOneWidget);
    expect(find.textContaining('lanes'), findsNothing);
    // No timeline has been read, so no lost time is claimed (task 2).
    expect(find.textContaining('Lost in 12h'), findsNothing);
  });

  testWidgets('a running factory says nothing on the health line', (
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
          lanesBusy: 4,
          lanes: 4,
          lostRecent: Duration.zero,
        ),
      ),
      width: 1440,
      height: 900,
    );

    // A running factory says nothing on the line, and lanes are the Workers
    // line's fact now.
    expect(find.text('Running'), findsNothing);
    expect(find.text('All 4 lanes busy'), findsNothing);
    expect(find.text('Lost now 0'), findsNothing);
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
      screen(model, statuses: decemberStatuses()),
      width: 1440,
      height: 900,
    );

    expect(find.text('Needs you'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Restack the capture branch'),
      ),
      findsOneWidget,
    );
  });

  testWidgets(
    'notable priorities are a word in the tail and normal stays silent',
    (tester) async {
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
        screen(
          model,
          statuses: statuses,
          foldOverrides: const {'queued': false},
        ),
        width: 1440,
        height: 900,
      );

      // A word in the tail of notable rows only; an inherited priority reads the
      // same, and its tooltip says which item raised it.
      final list = find.byType(FloorList);
      Finder word(String text) =>
          find.descendant(of: list, matching: find.text(text));
      expect(word('Urgent'), findsOneWidget);
      expect(word('High'), findsOneWidget);
      expect(word('Low'), findsOneWidget);
      expect(word('Normal'), findsNothing);
      expect(
        find.descendant(of: list, matching: find.byType(Pill)),
        findsNothing,
      );
      expect(
        tester
            .widget<Tip>(
              find.ancestor(of: word('High'), matching: find.byType(Tip)).first,
            )
            .message,
        'High — inherited from Urgent work. Own priority: Normal.',
      );
    },
  );

  group('the Moved dot', () {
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
      folded: const {},
      onOpen: (_) {},
      onAct: (_) {},
      onToggleGroup: (_) {},
      moved: moved,
    );

    testWidgets('the narrow card draws the Moved dot and its tooltip', (
      tester,
    ) async {
      final model = floor([answeredQuestion()], statuses: decemberStatuses());
      await pumpKit(
        tester,
        listOf(model, statuses: decemberStatuses(), moved: (_) => mark),
        width: 390,
        height: 900,
      );

      expect(movedDot, findsOneWidget);
      expect(
        tester.widget<Tip>(movedDot).message,
        'Moved · 3m ago\nStage: Implement → Checks',
      );
      // The 390 card still fits its action button under the dot.
      expect(tester.takeException(), isNull);
      expect(
        find.descendant(
          of: find.byType(FloorList),
          matching: find.widgetWithText(Btn, 'Answer'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('the wide line draws the Moved dot and its tooltip', (
      tester,
    ) async {
      final model = floor([answeredQuestion()], statuses: decemberStatuses());
      await pumpKit(
        tester,
        listOf(model, statuses: decemberStatuses(), moved: (_) => mark),
        width: 1200,
        height: 900,
      );

      expect(movedDot, findsOneWidget);
      expect(
        tester.widget<Tip>(movedDot).message,
        'Moved · 3m ago\nStage: Implement → Checks',
      );
    });

    testWidgets('a row whose moved returns null draws no dot', (tester) async {
      final model = floor([answeredQuestion()], statuses: decemberStatuses());
      await pumpKit(
        tester,
        listOf(model, statuses: decemberStatuses(), moved: (_) => null),
        width: 1200,
        height: 900,
      );
      expect(movedDot, findsNothing);
    });

    testWidgets('moved absent draws no dot', (tester) async {
      final model = floor([answeredQuestion()], statuses: decemberStatuses());
      await pumpKit(
        tester,
        listOf(model, statuses: decemberStatuses()),
        width: 1200,
        height: 900,
      );
      expect(movedDot, findsNothing);
    });
  });

  group('the outline', () {
    FactoryItem outlinedItem() => factoryItem(
      id: 'wo-outline',
      title: 'Checks station on the assembly line',
      state: 'implementing',
      project: '/home/u/marshal',
      plan: [for (var i = 1; i <= 6; i++) '## Task $i\nDo step $i.\n'].join(),
      effects: [
        factoryEffect(
          'implement',
          poolModel: 'openscale.so/deepseek-v4.1-flash',
        ),
        factoryEffect('review', poolModel: 'opencode-go/deepseek-v4.1-flash'),
      ],
      prs: [factoryPR(number: 857, draft: true)],
      rounds: [
        factoryRound(
          number: 1,
          causes: const ['first'],
          ci: factoryCI(checks: [factoryCheck()]),
        ),
      ],
    );

    FloorModel outlinedModel() => floor([outlinedItem()]);

    OutlineReader readerFor(
      FloorModel model, {
      Future<FactoryItemOverview?> Function(String host, String id)? onRead,
    }) {
      final factory = OutlineTestFactory({
        for (final order in model.allOrders)
          (order.host, order.item.id): order.item,
      })..onRead = onRead ?? (host, id) async => outlineOverview(itemID: id);
      addTearDown(factory.dispose);
      final reader = outlineReader(factory);
      addTearDown(reader.dispose);
      return reader;
    }

    testWidgets('resting on a row shows who builds and reviews it', (
      tester,
    ) async {
      final model = outlinedModel();
      final reader = readerFor(
        model,
        onRead: (host, id) async => outlineOverview(
          itemID: id,
          goal: 'The assembly line shows its checks as a station of their own.',
          steps: [
            outlineStep(1, 'Read the event', 'done'),
            outlineStep(2, 'Shape the row', 'done'),
            outlineStep(3, 'Each page uses its shape', 'doing'),
            outlineStep(4, 'Write the test', 'pending'),
          ],
          rounds: [outlineRound(1, line: 'Sent back: 4 faults. More.')],
        ),
      );
      await pumpKit(
        tester,
        screen(
          model,
          statuses: {
            ('strix', 'wo-outline'): factoryStatusOf(
              'wo-outline',
              waitingOn: 'worker',
            ),
          },
          outlines: reader,
        ),
        width: 1440,
        height: 900,
      );

      await hover(
        tester,
        find.descendant(
          of: find.byType(FloorList),
          matching: find.text('Checks station on the assembly line'),
        ),
      );
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(find.text('Builder'), findsOneWidget);
      expect(find.text('Reviewer'), findsOneWidget);
      expect(find.text('deepseek-v4.1-flash'), findsNWidgets(2));
      expect(find.text('Openscale · default effort'), findsOneWidget);
      expect(find.text('2 of 4 steps done'), findsOneWidget);
      expect(find.text('Now: Each page uses its shape'), findsOneWidget);
      expect(find.text('Pull request'), findsOneWidget);
      expect(find.text('#857 draft · 1 of 1 check passed'), findsOneWidget);
      expect(find.text('Round 1: Sent back: 4 faults.'), findsOneWidget);
    });

    testWidgets('the outline opens before the overview has arrived and fills '
        'in after', (tester) async {
      final model = outlinedModel();
      final pending = Completer<FactoryItemOverview?>();
      final reader = readerFor(model, onRead: (host, id) => pending.future);
      await pumpKit(
        tester,
        screen(
          model,
          statuses: {
            ('strix', 'wo-outline'): factoryStatusOf(
              'wo-outline',
              waitingOn: 'worker',
            ),
          },
          outlines: reader,
        ),
        width: 1440,
        height: 900,
      );
      await hover(
        tester,
        find.descendant(
          of: find.byType(FloorList),
          matching: find.text('Checks station on the assembly line'),
        ),
      );
      await tester.pump(const Duration(milliseconds: 600));
      expect(find.text('Builder'), findsOneWidget);
      expect(find.text('6 steps'), findsOneWidget);
      expect(find.text('1 of 4 steps done'), findsNothing);

      pending.complete(
        outlineOverview(
          itemID: 'wo-outline',
          steps: [
            outlineStep(1, 'Read the event', 'done'),
            outlineStep(2, 'Shape the row', 'doing'),
            outlineStep(3, 'Write the test', 'pending'),
            outlineStep(4, 'Approve it', 'pending'),
          ],
        ),
      );
      await tester.pump();
      expect(find.text('1 of 4 steps done'), findsOneWidget);
      expect(find.text('Now: Shape the row'), findsOneWidget);
    });

    testWidgets('the item open beside the list has no outline', (tester) async {
      final model = outlinedModel();
      final reader = readerFor(model);
      final statuses = {
        ('strix', 'wo-outline'): factoryStatusOf(
          'wo-outline',
          waitingOn: 'worker',
        ),
      };
      await pumpKit(
        tester,
        SizedBox(
          width: 304,
          child: FloorList(
            column: true,
            outlines: reader,
            selected: (host: 'strix', id: 'wo-outline'),
            groups: floorGroupsOf(model, now, statuses: statuses),
            folded: const {},
            onOpen: (_) {},
            onAct: (_) {},
            onToggleGroup: (_) {},
          ),
        ),
        width: 800,
        height: 900,
      );
      await hover(
        tester,
        find.descendant(
          of: find.byType(FloorList),
          matching: find.text('Checks station on the assembly line'),
        ),
      );
      await tester.pump(const Duration(milliseconds: 600));
      expect(find.text('Builder'), findsNothing);
    });

    testWidgets('sweeping over rows reads nothing', (tester) async {
      final model = floor([outlinedItem(), answeredQuestion()]);
      final factory = OutlineTestFactory({
        for (final order in model.allOrders)
          (order.host, order.item.id): order.item,
      })..onRead = (host, id) async => outlineOverview(itemID: id);
      addTearDown(factory.dispose);
      final reader = outlineReader(factory);
      addTearDown(reader.dispose);
      await pumpKit(
        tester,
        screen(
          model,
          statuses: {
            ('strix', 'wo-outline'): factoryStatusOf(
              'wo-outline',
              waitingOn: 'worker',
            ),
            ...decemberStatuses(),
          },
          outlines: reader,
        ),
        width: 1440,
        height: 900,
      );
      final first = find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Checks station on the assembly line'),
      );
      final second = find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Restack the capture branch'),
      );
      final mouse = await hover(tester, first);
      await tester.pump(const Duration(milliseconds: 80));
      await mouse.moveTo(tester.getCenter(second));
      await tester.pump(const Duration(milliseconds: 80));
      await mouse.moveTo(const Offset(1, 1));
      await tester.pump(const Duration(milliseconds: 300));
      expect(factory.reads, isEmpty);
    });

    testWidgets('over the priority word only its own tooltip shows', (
      tester,
    ) async {
      final model = outlinedModel();
      final reader = readerFor(model);
      await pumpKit(
        tester,
        screen(
          model,
          statuses: {
            ('strix', 'wo-outline'): factoryStatusOf(
              'wo-outline',
              waitingOn: 'worker',
              priority: 'high',
              effectivePriority: 'high',
            ),
          },
          outlines: reader,
        ),
        width: 1440,
        height: 900,
      );
      await hover(
        tester,
        find.descendant(
          of: find.byType(FloorList),
          matching: find.text('High'),
        ),
      );
      await tester.pump(const Duration(milliseconds: 600));
      expect(find.text('Runs ahead of normal and low work'), findsOneWidget);
      expect(find.text('Builder'), findsNothing);
    });

    testWidgets('a press on a row with an outline open opens the item', (
      tester,
    ) async {
      final model = outlinedModel();
      final reader = readerFor(model);
      final opened = <String>[];
      await pumpKit(
        tester,
        screen(
          model,
          statuses: {
            ('strix', 'wo-outline'): factoryStatusOf(
              'wo-outline',
              waitingOn: 'worker',
            ),
          },
          outlines: reader,
          onSelectOrder: (host, id) => opened.add(id),
        ),
        width: 1440,
        height: 900,
      );
      final title = find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Checks station on the assembly line'),
      );
      await hover(tester, title);
      await tester.pump(const Duration(milliseconds: 600));
      expect(find.text('Builder'), findsOneWidget);
      await tester.tap(title.first);
      await tester.pump();
      expect(opened, ['wo-outline']);
    });
  });

  group('a stack in the Work list', () {
    FactoryItem baseItem({String state = 'ready'}) => factoryItem(
      id: 'wo-base',
      title: 'Search remembers its filters',
      state: state,
      project: '/home/u/marshal',
      prs: [factoryPR(number: 16, headSHA: 'head-a')],
    );
    FactoryItem topItem({
      String state = 'ready',
      FactoryCompletion? completion,
    }) => factoryItem(
      id: 'wo-top',
      title: 'Filters can be shared',
      state: state,
      project: '/home/u/marshal',
      needs: const ['wo-base'],
      stack: FactoryStack.fromJson({
        'baseBranch': 'factory/wo-base',
        'kind': 'need',
        'state': 'stacked',
        'needs': [
          {'itemId': 'wo-base', 'headSha': 'head-a', 'merged': false},
        ],
      }),
      prs: [
        factoryPR(number: 17, headSHA: 'head-b', baseRef: 'factory/wo-base'),
      ],
      completion: completion,
    );
    Map<(String, String), FactoryItemStatus> statuses(
      List<FactoryItem> items,
    ) => {
      for (final item in items)
        ('strix', item.id): factoryStatusOf(
          item.id,
          waitingOn: 'person',
          since: DateTime.utc(2026, 12, 12, 8),
        ),
    };
    StackMergeModel sheetModel() => StackMergeModel(
      itemID: 'wo-top',
      initialPreview: const FactoryStackPreview(
        rows: [
          FactoryStackPreviewRow(
            itemID: 'wo-base',
            title: 'Search remembers its filters',
            version: 1,
            number: 16,
            headSHA: 'head-a',
            checks: 'passed',
            findings: 0,
          ),
          FactoryStackPreviewRow(
            itemID: 'wo-top',
            title: 'Filters can be shared',
            version: 1,
            number: 17,
            headSHA: 'head-b',
            needs: ['wo-base'],
            checks: 'passed',
            findings: 0,
          ),
        ],
      ),
      preview: (_) async => const FactoryStackPreview(rows: []),
      merge: (_) async =>
          const FactoryStackMergeAnswer(id: 'stack-1', items: []),
    );

    testWidgets('the box holds both rows in order with one button', (
      tester,
    ) async {
      final items = [baseItem(), topItem()];
      final model = floor(items, statuses: statuses(items));
      await pumpKit(
        tester,
        FloorList(
          groups: floorGroupsOf(
            model,
            now,
            statuses: {
              for (final item in items)
                ('strix', item.id): factoryStatusOf(
                  item.id,
                  waitingOn: 'person',
                ),
            },
          ),
          folded: const {},
          onOpen: (_) {},
          onAct: (_) {},
          onToggleGroup: (_) {},
          stackMergeFor: (_, _) => sheetModel(),
        ),
        width: 800,
        height: 900,
      );

      expect(find.text('Merges first \u00B7 #16'), findsOneWidget);
      expect(find.text('Built on the one above \u00B7 #17'), findsOneWidget);
      expect(find.text('Built on each other'), findsOneWidget);
      expect(find.text('Merge stack (2)'), findsOneWidget);
      final baseY = tester
          .getTopLeft(find.text('Search remembers its filters'))
          .dy;
      final topY = tester.getTopLeft(find.text('Filters can be shared')).dy;
      expect(baseY, lessThan(topY));
    });

    testWidgets('the button opens the same sheet for the top item', (
      tester,
    ) async {
      final items = [baseItem(), topItem()];
      final model = floor(items, statuses: statuses(items));
      String? asked;
      await pumpKit(
        tester,
        FloorList(
          groups: floorGroupsOf(
            model,
            now,
            statuses: {
              for (final item in items)
                ('strix', item.id): factoryStatusOf(
                  item.id,
                  waitingOn: 'person',
                ),
            },
          ),
          folded: const {},
          onOpen: (_) {},
          onAct: (_) {},
          onToggleGroup: (_) {},
          stackMergeFor: (_, id) {
            asked = id;
            return sheetModel();
          },
        ),
        width: 800,
        height: 900,
      );

      await tester.tap(find.text('Merge stack (2)'));
      await tester.pumpAndSettle();
      expect(asked, 'wo-top');
      expect(find.text('Merge 2 pull requests in order'), findsOneWidget);
    });

    testWidgets('a running stack shows the progress line and no button', (
      tester,
    ) async {
      const mergeItems = [
        FactoryStackMergeItem(itemID: 'wo-base', title: 'Base', number: 16),
        FactoryStackMergeItem(itemID: 'wo-top', title: 'Top', number: 17),
      ];
      FactoryCompletion stackOn(String state) => FactoryCompletion.fromJson({
        'status': 'open',
        'stack': {
          'id': 'stack-1',
          'by': 'alice',
          'at': '2026-12-12T10:00:00Z',
          'strategy': 'squash',
          'items': [for (final each in mergeItems) each.toJson()],
          'revision': 1,
          'state': state,
        },
      });
      final items = [baseItem(), topItem(completion: stackOn('merging'))];
      final withStack = [
        factoryItem(
          id: 'wo-base',
          title: 'Search remembers its filters',
          state: 'ready',
          project: '/home/u/marshal',
          prs: [factoryPR(number: 16, headSHA: 'head-a')],
          completion: FactoryCompletion.fromJson({
            'status': 'open',
            'stack': {
              'id': 'stack-1',
              'by': 'alice',
              'at': '2026-12-12T10:00:00Z',
              'strategy': 'squash',
              'items': [for (final each in mergeItems) each.toJson()],
              'revision': 1,
              'state': 'merged',
            },
          }),
        ),
        items.last,
      ];
      final model = floor(withStack, statuses: statuses(withStack));
      await pumpKit(
        tester,
        FloorList(
          groups: floorGroupsOf(
            model,
            now,
            statuses: {
              for (final item in withStack)
                ('strix', item.id): factoryStatusOf(
                  item.id,
                  waitingOn: 'person',
                ),
            },
          ),
          folded: const {},
          onOpen: (_) {},
          onAct: (_) {},
          onToggleGroup: (_) {},
          stackMergeFor: (_, _) => sheetModel(),
          stackProgressFor: (_) => const StackProgress(
            id: 'stack-1',
            rows: [
              (
                itemID: 'wo-base',
                title: 'Search remembers its filters',
                number: 16,
                state: FactoryStackMergeState.factoryStackMergeMerged,
                line: 'Merged',
              ),
              (
                itemID: 'wo-top',
                title: 'Filters can be shared',
                number: 17,
                state: FactoryStackMergeState.factoryStackMergeWaiting,
                line: 'Rebased without changes. 11 of 13 checks passed.',
              ),
            ],
            merged: 1,
            state: StackProgressState.running,
            line: 'Merged 1 of 2. Waiting for checks on #17.',
          ),
        ),
        width: 800,
        height: 900,
      );

      expect(
        find.text('Merged 1 of 2. Waiting for checks on #17.'),
        findsOneWidget,
      );
      expect(find.text('Merge stack (2)'), findsNothing);
    });

    testWidgets(
      'a filtered list keeps the rows it holds and hides the button',
      (tester) async {
        final items = [baseItem(), topItem()];
        final model = floor(items, statuses: statuses(items));
        final group = floorGroupsOf(
          model,
          now,
          statuses: {
            for (final item in items)
              ('strix', item.id): factoryStatusOf(item.id, waitingOn: 'person'),
          },
        ).single;
        final filtered = FloorListGroup(
          key: group.key,
          title: group.title,
          rows: [group.rows.last],
          stacks: group.stacks,
        );
        await pumpKit(
          tester,
          FloorList(
            groups: [filtered],
            folded: const {},
            onOpen: (_) {},
            onAct: (_) {},
            onToggleGroup: (_) {},
            stackMergeFor: (_, _) => sheetModel(),
          ),
          width: 800,
          height: 900,
        );

        expect(find.text('Filters can be shared'), findsOneWidget);
        expect(find.text('Search remembers its filters'), findsNothing);
        expect(find.text('Merge stack (2)'), findsNothing);
      },
    );

    testWidgets('the box fits a phone width without overflow', (tester) async {
      final items = [baseItem(), topItem()];
      final model = floor(items, statuses: statuses(items));
      await pumpKit(
        tester,
        FloorList(
          phone: true,
          groups: floorGroupsOf(
            model,
            now,
            statuses: {
              for (final item in items)
                ('strix', item.id): factoryStatusOf(
                  item.id,
                  waitingOn: 'person',
                ),
            },
          ),
          folded: const {},
          onOpen: (_) {},
          onAct: (_) {},
          onToggleGroup: (_) {},
          stackMergeFor: (_, _) => sheetModel(),
        ),
        width: 390,
        height: 900,
      );

      expect(find.text('Merge stack (2)'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('a dissolving box does not duplicate a row key', (
      tester,
    ) async {
      final items = [baseItem(), topItem()];
      final model = floor(items, statuses: statuses(items));
      final groups = floorGroupsOf(
        model,
        now,
        statuses: {
          for (final item in items)
            ('strix', item.id): factoryStatusOf(item.id, waitingOn: 'person'),
        },
      );
      await pumpKit(
        tester,
        FloorList(
          groups: groups,
          folded: const {},
          onOpen: (_) {},
          onAct: (_) {},
          onToggleGroup: (_) {},
          stackMergeFor: (_, _) => sheetModel(),
        ),
        width: 800,
        height: 900,
      );
      expect(find.text('Built on each other'), findsOneWidget);
      final plain = [
        for (final group in groups)
          FloorListGroup(key: group.key, title: group.title, rows: group.rows),
      ];
      await pumpKit(
        tester,
        FloorList(
          groups: plain,
          folded: const {},
          onOpen: (_) {},
          onAct: (_) {},
          onToggleGroup: (_) {},
          stackMergeFor: (_, _) => sheetModel(),
        ),
        width: 800,
        height: 900,
      );
      await tester.pump(const Duration(milliseconds: 100));
      await tester.pump(const Duration(milliseconds: 400));
      expect(tester.takeException(), isNull);
      expect(find.text('Built on each other'), findsNothing);
    });

    testWidgets('the keyboard moves through a box in row order', (
      tester,
    ) async {
      final items = [baseItem(), topItem()];
      final model = floor(items, statuses: statuses(items));
      final groups = floorGroupsOf(
        model,
        now,
        statuses: {
          for (final item in items)
            ('strix', item.id): factoryStatusOf(item.id, waitingOn: 'person'),
        },
      );
      final opened = <String>[];
      var selected = (host: 'strix', id: 'wo-base');
      await pumpKit(
        tester,
        StatefulBuilder(
          builder: (context, setState) => FloorList(
            groups: groups,
            folded: const {},
            selected: selected,
            onOpen: (row) {
              final id = row.order.item.id;
              opened.add(id);
              setState(() => selected = (host: 'strix', id: id));
            },
            onAct: (_) {},
            onToggleGroup: (_) {},
            stackMergeFor: (_, _) => sheetModel(),
          ),
        ),
        width: 800,
        height: 900,
      );
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
      await tester.pump();
      expect(opened, ['wo-top']);
      await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
      await tester.pump();
      expect(opened, ['wo-top', 'wo-base']);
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

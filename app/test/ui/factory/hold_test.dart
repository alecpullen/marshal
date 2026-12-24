import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/factory_hold.dart';
import 'package:marshal_app/src/model/work_item_model.dart'
    show Stage, completeLabel, statusOfItem;
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/dag_model.dart' show FloorDag;
import 'package:marshal_app/src/ui/factory/hold_sheets.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';

import '../../model/support.dart' show factoryItem;
import '../../support/screens.dart';

final _now = DateTime.utc(2026, 11, 17, 12);

HoldView _hold({
  String kind = 'person',
  String? name = 'sam',
  String caller = 'sam',
  Actor? callerActor,
}) => HoldView.of(
  FactoryItem.fromJson({
    ...factoryItem().toJson(),
    'hold': {
      'id': 'hold-1',
      'state': 'in_force',
      'owner': {'kind': kind, 'name': ?name},
      'reason': 'finishing by hand',
      'since': '2026-11-17T07:00:00Z',
      'head': 'abc',
    },
  }),
  const FactoryItemStatus(
    itemID: 'item-1',
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '',
    waitingSince: '',
    actions: ['take_over'],
    ownerActions: ['extend_hold', 'release_hold', 'take_over'],
  ),
  caller:
      callerActor ??
      (kind == 'unidentified'
          ? const Actor(kind: 'unidentified')
          : Actor(kind: 'person', name: caller)),
  callerState: CallerState.known,
)!;

/// Hold commands that record what was sent, and refuse when told to.
class _Commands {
  _Commands({this.hold, this.hasRound = true, this.refuse = false});

  final HoldView? hold;
  final bool hasRound;
  final bool refuse;
  final sent = <String>[];

  Future<Object?> _send(String what) async {
    sent.add(what);
    if (refuse) throw BridgeFailure(409, 'This item changed.');
    return null;
  }

  HoldCommands get commands => HoldCommands(
    changes: ValueNotifier(0),
    read: () => HoldSubject(
      title: 'Settings screen',
      hold: hold,
      hasRound: hasRound,
      namesOff: hold?.unnamed ?? false,
    ),
    hold: ({required reason, until, stopStep = false}) =>
        _send('hold $reason $until'),
    extend: (id, until) => _send('extend $id'),
    release: (id, mode) => _send('release $id ${mode.wire}'),
    takeOver: (id, reason) => _send('take_over $id $reason'),
  );
}

Future<void> _pump(WidgetTester tester, HoldAsk ask, _Commands commands) async {
  tester.view.physicalSize = const Size(800, 900);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: holdSheetFor(ask, [commands.commands], now: () => _now),
    ),
  );
}

Btn _button(WidgetTester tester, String label) =>
    tester.widget<Btn>(find.widgetWithText(Btn, label));

Future<void> _screen(WidgetTester tester, String name) async {
  tester.view.physicalSize = const Size(1440, 900);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: screens.firstWhere((s) => s.name == name).ready(),
    ),
  );
}

void main() {
  testWidgets('a refused hold keeps the reason and says who has it', (
    tester,
  ) async {
    final commands = _Commands(refuse: true);
    await _pump(tester, HoldAsk.take, commands);
    expect(_button(tester, 'Hold').onTap, isNull, reason: 'no reason yet');

    await tester.enterText(find.byType(EditableText), 'by hand');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Hold'));
    await tester.pumpAndSettle();

    expect(commands.sent, ['hold by hand null']);
    expect(find.text('by hand'), findsOneWidget);
    expect(find.textContaining('This item changed.'), findsOneWidget);
    expect(find.text(holdNowWords(null)), findsOneWidget);
  });

  testWidgets('release asks which is true and explains each', (tester) async {
    final commands = _Commands(hold: _hold());
    await _pump(tester, HoldAsk.release, commands);
    expect(find.text(handBackWords), findsOneWidget);
    expect(find.text(finishedWords), findsOneWidget);
    expect(_button(tester, 'Release').onTap, isNull);

    await tester.tap(find.text(finishedLabel));
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Release'));
    await tester.pumpAndSettle();
    expect(commands.sent, ['release hold-1 finished']);
  });

  testWidgets('nothing published cannot be called finished', (tester) async {
    await _pump(
      tester,
      HoldAsk.release,
      _Commands(hold: _hold(), hasRound: false),
    );
    expect(_button(tester, finishedLabel).onTap, isNull);
    expect(find.textContaining('Nothing has been published'), findsOneWidget);
  });

  testWidgets('take over shows the holder and needs a reason', (tester) async {
    final commands = _Commands(hold: _hold(caller: 'alex'));
    await _pump(tester, HoldAsk.takeOver, commands);
    expect(find.textContaining('Held by sam since'), findsOneWidget);
    expect(find.text('Why: finishing by hand'), findsOneWidget);
    expect(find.textContaining('has not moved'), findsOneWidget);
    expect(_button(tester, 'Take over').onTap, isNull);

    await tester.enterText(find.byType(EditableText), 'sam is away');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Take over'));
    await tester.pumpAndSettle();
    expect(commands.sent, ['take_over hold-1 sam is away']);
  });

  testWidgets('with names off an unnamed caller confirms before extending', (
    tester,
  ) async {
    await _pump(
      tester,
      HoldAsk.extend,
      _Commands(hold: _hold(kind: 'unidentified', name: null)),
    );
    expect(
      find.textContaining(
        'Names are off: anyone here may have taken this hold',
      ),
      findsOneWidget,
    );
    expect(find.text(turnNamesOnWords), findsOneWidget);
    expect(find.text(namesOffWords), findsNothing);
    expect(_button(tester, 'Extend').onTap, isNotNull);
  });

  testWidgets('with names off an unnamed caller confirms before releasing', (
    tester,
  ) async {
    await _pump(
      tester,
      HoldAsk.release,
      _Commands(hold: _hold(kind: 'unidentified', name: null)),
    );
    expect(
      find.textContaining(
        'Names are off: anyone here may have taken this hold',
      ),
      findsOneWidget,
    );
    expect(find.text(namesOffWords), findsNothing);
    expect(_button(tester, 'Release').onTap, isNull, reason: 'no mode yet');

    await tester.tap(find.widgetWithText(Btn, handBackLabel));
    await tester.pump();
    expect(_button(tester, 'Release').onTap, isNotNull);
  });

  testWidgets(
    'with names off a named caller is refused and told how to fix it',
    (tester) async {
      await _pump(
        tester,
        HoldAsk.extend,
        _Commands(
          hold: _hold(
            kind: 'unidentified',
            name: null,
            callerActor: const Actor(kind: 'person', name: 'alex'),
          ),
        ),
      );
      expect(find.text(namesOffWords), findsOneWidget);
      expect(find.text(turnNamesOnWords), findsOneWidget);
      expect(_button(tester, 'Extend').onTap, isNull);
    },
  );

  testWidgets('a held item\u2019s page offers its holder release and extend', (
    tester,
  ) async {
    await _screen(tester, 'work item · held by you');
    expect(find.text('Held by you'), findsOneWidget);
    expect(_button(tester, releaseLabel).onTap, isNotNull);
    expect(_button(tester, extendLabel).onTap, isNotNull);
    expect(find.widgetWithText(Btn, takeOverLabel), findsNothing);
  });

  testWidgets('anyone else reads why release is disabled, and may take over', (
    tester,
  ) async {
    await _screen(tester, 'work item · held by another person');
    expect(_button(tester, releaseLabel).onTap, isNull);
    expect(_button(tester, takeOverLabel).onTap, isNotNull);
    expect(find.textContaining('Take it over to act on it'), findsOneWidget);
  });

  testWidgets('a passed end time asks for extend, release or let go', (
    tester,
  ) async {
    await _screen(tester, 'work item · a hold past its end time');
    expect(find.textContaining('end time has passed'), findsWidgets);
    expect(_button(tester, releaseLabel).onTap, isNotNull);
    expect(_button(tester, extendLabel).onTap, isNotNull);
  });

  testWidgets('a row\u2019s menu offers Hold only where the status lists it', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    FloorOrderSummary order(String id, String title) {
      final item = factoryItem(id: id, title: title);
      return FloorOrderSummary(
        host: 'local',
        item: item,
        code: '',
        projectName: 'alpha',
        stage: Stage.implement,
        status: statusOfItem(item),
        doneSteps: 0,
        totalSteps: 0,
        progressLabel: '',
        summaryLabel: '',
        summaryStatus: statusOfItem(item),
        dag: const FloorDag(nodes: [], edges: [], defaultSelectedId: null),
      );
    }

    FactoryItemStatus status(String id, List<String> actions) =>
        FactoryItemStatus(
          itemID: id,
          retryNeedsRounds: false,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: '',
          waitingSince: '2026-11-17T11:00:00Z',
          waitingOn: 'worker',
          actions: actions,
        );

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: NowPlace(
          asks: const [],
          orders: [order('a', 'Billing export'), order('b', 'Search')],
          statuses: {
            ('local', 'a'): status('a', const ['hold']),
            ('local', 'b'): status('b', const []),
          },
          now: _now,
          holdFor: (host, id) => _Commands().commands,
        ),
      ),
    );
    expect(find.byIcon(Glyphs.ellipsis), findsOneWidget);
    await tester.tap(find.byIcon(Glyphs.ellipsis));
    await tester.pump();
    await tester.tap(find.text(holdLabel));
    await tester.pump();
    expect(find.text(holdSheetTitle(HoldAsk.take)), findsOneWidget);
  });

  testWidgets('a held, ready item has one main button', (tester) async {
    await _screen(tester, 'work item · held, ready to finish');
    final primaries = tester
        .widgetList<Btn>(find.byType(Btn))
        .where((button) => button.primary)
        .toList();
    expect(primaries, hasLength(1));
    expect(primaries.single.label, releaseLabel);
  });

  testWidgets('the finish is still offered', (tester) async {
    await _screen(tester, 'work item · held, ready to finish');
    final finish = find.widgetWithText(Btn, completeLabel);
    expect(finish, findsOneWidget);
    expect(tester.widget<Btn>(finish).onTap, isNotNull);
    expect(tester.widget<Btn>(finish).primary, isFalse);
  });

  testWidgets('a ready item that is not held keeps its main button', (
    tester,
  ) async {
    await _screen(tester, 'work item · nothing left for a person');
    final primaries = tester
        .widgetList<Btn>(find.byType(Btn))
        .where((button) => button.primary)
        .toList();
    expect(primaries.map((button) => button.label), contains(completeLabel));
  });

  testWidgets('a held item\u2019s decision is disabled for anyone else', (
    tester,
  ) async {
    await _screen(tester, 'work item · held by another person');
    final complete = _button(tester, 'Complete');
    expect(complete.onTap, isNull);
    expect(
      find.byWidgetPredicate(
        (w) => w is Tip && w.message.contains('sam holds this item'),
      ),
      findsWidgets,
    );
  });
}


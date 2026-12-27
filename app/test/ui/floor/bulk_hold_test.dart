import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/ui/factory/hold_sheets.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

/// Work's several-at-once holds and releases (W4): a row's *Select* puts a
/// check before each row and a bar with the count, the actions and *Done*; one
/// form acts on every picked item, and what failed stays picked with its
/// reason.
String fakeTitle(String id) => switch (id) {
  'wo-1' => 'First item',
  'wo-2' => 'Second item',
  _ => 'Third item',
};

void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  final fakes = <(String, String), _FakeHold>{};

  _FakeHold fake(
    String id,
    String title, {
    bool canHold = true,
    bool refuse = false,
  }) => fakes[('local', id)] = _FakeHold(
    id,
    title,
    canHold: canHold,
    refuse: refuse,
  );

  FloorModel floorOf(List<String> ids) => buildFloorModel(
    items: [
      for (final id in ids)
        (
          host: 'local',
          item: factoryItem(
            id: id,
            title: fakeTitle(id),
            state: 'implementing',
            project: '/home/u/marshal',
          ),
        ),
    ],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    now: now,
  );

  Future<void> pumpFloor(WidgetTester tester, FloorModel model) async {
    final statuses = {
      for (final order in model.allOrders)
        (order.host, order.item.id): factoryStatusOf(
          order.item.id,
          waitingOn: 'worker',
        ),
    };
    await pumpKit(
      tester,
      FloorScreen(
        model: model,
        now: now,
        groups: floorListGroups(
          model.allOrders,
          statuses,
          FloorGrouping.waitingOn,
          now,
        ),
        holdFor: (host, id) => fakes[(host, id)]?.commands,
        rowMenu: (context, row) => const [],
        onAttachTui: (_) {},
      ),
      width: 1440,
      height: 900,
    );
  }

  /// A few frames, without waiting for a running status dot to settle.
  Future<void> settle(WidgetTester tester) async {
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
    await tester.pump();
  }

  /// Starts selection from the first row's *Select* menu choice.
  Future<void> selectFirst(WidgetTester tester) async {
    await tester.tap(find.byTooltip('More actions for First item'));
    await settle(tester);
    await tester.tap(find.text('Select'));
    await settle(tester);
  }

  testWidgets('one form holds three items', (tester) async {
    fake('wo-1', 'First item');
    fake('wo-2', 'Second item');
    fake('wo-3', 'Third item');
    await pumpFloor(tester, floorOf(const ['wo-1', 'wo-2', 'wo-3']));

    await selectFirst(tester);
    await tester.tap(find.text('Second item'));
    await tester.pump();
    await tester.tap(find.text('Third item'));
    await tester.pump();
    expect(find.text('3 selected'), findsOneWidget);

    await tester.tap(find.widgetWithText(Btn, holdLabel));
    await settle(tester);
    expect(find.text('Hold 3 items?'), findsOneWidget);

    await tester.enterText(find.byType(EditableText), 'by hand');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, '1 hour'));
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Hold'));
    await settle(tester);

    final until = now.add(const Duration(hours: 1)).toIso8601String();
    for (final id in const ['wo-1', 'wo-2', 'wo-3']) {
      expect(fakes[('local', id)]!.calls, ['hold by hand $until'], reason: id);
    }
    expect(find.text('Held 3 of 3'), findsOneWidget);
  });

  testWidgets('a mixed selection cannot be held, and says why', (tester) async {
    fake('wo-1', 'First item');
    fake('wo-2', 'Second item', canHold: false);
    await pumpFloor(tester, floorOf(const ['wo-1', 'wo-2']));

    await selectFirst(tester);
    await tester.tap(find.text('Second item'));
    await tester.pump();
    expect(find.text('2 selected'), findsOneWidget);

    final hold = find.widgetWithText(Btn, holdLabel);
    expect(tester.widget<Btn>(hold).onTap, isNull);
    expect(
      hasTip(
        tester,
        find.descendant(of: hold, matching: find.text(holdLabel)),
        'Second item: The factory does not offer a hold on this item',
      ),
      isTrue,
    );
  });

  testWidgets('what failed stays selected with its reason', (tester) async {
    fake('wo-1', 'First item');
    fake('wo-2', 'Second item', refuse: true);
    fake('wo-3', 'Third item');
    await pumpFloor(tester, floorOf(const ['wo-1', 'wo-2', 'wo-3']));

    await selectFirst(tester);
    await tester.tap(find.text('Second item'));
    await tester.pump();
    await tester.tap(find.text('Third item'));
    await tester.pump();

    await tester.tap(find.widgetWithText(Btn, holdLabel));
    await settle(tester);
    await tester.enterText(find.byType(EditableText), 'by hand');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Hold'));
    await settle(tester);

    // The two that were held are no longer selected; the one that failed is.
    expect(find.text('1 selected'), findsOneWidget);
    expect(find.text('Held 2 of 3'), findsOneWidget);
    expect(
      find.textContaining('the bridge refused Second item'),
      findsOneWidget,
    );
    expect(find.byTooltip('Unselect Second item'), findsOneWidget);
  });
}

/// One item's hold commands in a floor fixture, recording what each sent.
class _FakeHold {
  _FakeHold(this.id, this.title, {this.canHold = true, this.refuse = false});

  final String id;
  final String title;
  final bool canHold;
  final bool refuse;
  final calls = <String>[];
  final changes = ValueNotifier(0);

  HoldCommands get commands => HoldCommands(
    host: 'local',
    itemID: id,
    changes: changes,
    read: () => HoldSubject(title: title, canHold: canHold),
    hold:
        ({
          required String reason,
          DateTime? until,
          bool stopStep = false,
        }) async {
          calls.add('hold $reason ${until?.toIso8601String() ?? ''}');
          if (refuse) throw StateError('the bridge refused $title');
          return null;
        },
    extend: (holdID, until) async {
      calls.add('extend $holdID');
      return null;
    },
    release: (holdID, mode) async {
      calls.add('release $holdID ${mode.wire}');
      if (refuse) throw StateError('the bridge refused $title');
      return null;
    },
    takeOver: (holdID, reason) async {
      calls.add('takeover $holdID $reason');
      return null;
    },
  );
}

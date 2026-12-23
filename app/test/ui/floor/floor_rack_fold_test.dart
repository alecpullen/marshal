import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'rack_fixture.dart';

/// The Floor's worker rack folds: open on Work until a person folds it to one
/// summary line, with its parked sessions in a group of their own, closed until
/// it is opened.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Future<List<Map<String, bool>>> pumpFloor(
    WidgetTester tester, {
    double width = 1440,
    Map<String, bool>? foldOverrides,
    void Function(String host, String id)? onOpenTranscript,
  }) async {
    final reported = <Map<String, bool>>[];
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = Size(width, 2400);
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: FloorScreen(
          model: manyParkedRackFloor(now: now),
          now: now,
          foldOverrides: foldOverrides,
          onFolded: reported.add,
          onNewWorkOrder: () {},
          onSelectOrder: (_, _) {},
          onSelectProject: (_) {},
          onSelectHost: (_) {},
          onAttachTui: (_) {},
          onOpenTranscript: onOpenTranscript ?? (_, _) {},
        ),
      ),
    );
    return reported;
  }

  final rack = find.byType(WorkerRack);
  const summary = '8 of 8 lanes busy · 5 running · 31 parked';

  // A phone has no folding rack: it is one line that opens a sheet (D14).
  testWidgets('at 390 the rack is one line that opens in a sheet', (
    tester,
  ) async {
    await pumpFloor(tester, width: 390);
    expect(rack, findsNothing);
    expect(find.text(summary), findsOneWidget);

    await tester.ensureVisible(find.text('Workers'));
    await tester.pump();
    await tester.tap(find.text('Workers'));
    await tester.pump();

    expect(find.byType(Sheet), findsOneWidget);
    expect(
      find.descendant(of: rack, matching: find.text('31 parked')),
      findsOneWidget,
    );
  });

  for (final width in [1440.0]) {
    group('at $width', () {
      testWidgets('the rack is one summary line once it is folded', (
        tester,
      ) async {
        await pumpFloor(
          tester,
          width: width,
          foldOverrides: const {'rack': true},
        );

        expect(
          find.descendant(of: rack, matching: find.text(summary)),
          findsOneWidget,
        );
        // Nothing of the workers, the lanes or the parked is drawn.
        expect(
          find
              .descendant(of: rack, matching: find.byType(Surface))
              .evaluate()
              .length,
          1,
        );
        expect(
          find.descendant(of: rack, matching: find.text('Lanes')),
          findsNothing,
        );
        expect(
          find.descendant(of: rack, matching: find.text('31 parked')),
          findsNothing,
        );
        expect(tester.getSize(rack).height, lessThan(100));
      });

      testWidgets('a tap on the line opens it, and the choice is reported', (
        tester,
      ) async {
        final reported = await pumpFloor(
          tester,
          width: width,
          foldOverrides: const {'rack': true},
        );

        await tester.ensureVisible(find.text(summary));
        await tester.tap(find.text(summary));
        await tester.pump();

        expect(reported.last['rack'], isFalse);
        expect(
          find.descendant(of: rack, matching: find.text('Lanes')),
          findsOneWidget,
        );
        // The parked sessions are one line, closed.
        expect(
          find.descendant(of: rack, matching: find.text('31 parked')),
          findsOneWidget,
        );
        expect(
          find.descendant(of: rack, matching: find.text('Parked order 1')),
          findsNothing,
        );
      });

      testWidgets('the rack starts open on Work, and folds when tapped', (
        tester,
      ) async {
        final reported = await pumpFloor(tester, width: width);

        // Work is where the workers are: the rack is open until a person folds
        // it, and its parked group stays closed.
        expect(
          find.descendant(of: rack, matching: find.text('Lanes')),
          findsOneWidget,
        );
        expect(
          find.descendant(of: rack, matching: find.text('Parked order 1')),
          findsNothing,
        );
        await tester.ensureVisible(find.text(summary));
        await tester.tap(find.text(summary));
        await tester.pump();
        expect(reported.last['rack'], isTrue);
        expect(
          find.descendant(of: rack, matching: find.text('Lanes')),
          findsNothing,
        );
      });

      testWidgets('the choice outlives the screen when its caller keeps it', (
        tester,
      ) async {
        await pumpFloor(
          tester,
          width: width,
          foldOverrides: const {'rack': false},
        );

        expect(
          find.descendant(of: rack, matching: find.text('Lanes')),
          findsOneWidget,
        );
        await tester.ensureVisible(find.text(summary));
        await tester.tap(find.text(summary));
        await tester.pump();
        expect(
          find.descendant(of: rack, matching: find.text('Lanes')),
          findsNothing,
        );
      });

      testWidgets('the parked group opens on its count, most relevant first', (
        tester,
      ) async {
        final reported = await pumpFloor(
          tester,
          width: width,
          foldOverrides: const {'rack': false},
        );

        final count = find.descendant(
          of: rack,
          matching: find.text('31 parked'),
        );
        await tester.ensureVisible(count);
        await tester.tap(count);
        await tester.pump();

        expect(reported.last['rack:parked'], isFalse);
        // The three whose items wait on the person lead the list; then the
        // newest.
        final details = [
          for (final w in tester.widgetList<Text>(
            find.descendant(
              of: rack,
              matching: find.textContaining('Parked order'),
            ),
          ))
            w.data!,
        ];
        expect(details, hasLength(31));
        expect(details.take(3), [
          'Parked order 6',
          'Parked order 17',
          'Parked order 28',
        ]);
        expect(details[3], 'Parked order 1');
      });

      testWidgets('a parked row still opens its transcript', (tester) async {
        (String, String)? opened;
        await pumpFloor(
          tester,
          width: width,
          foldOverrides: const {'rack': false, 'rack:parked': false},
          onOpenTranscript: (host, id) => opened = (host, id),
        );

        final row = find.descendant(
          of: rack,
          matching: find.text('Parked order 1'),
        );
        await tester.ensureVisible(row);
        await tester.tap(row);
        expect(opened, ('strix', 'ag-parked-0'));
      });
    });
  }

  testWidgets('every control has a tooltip', (tester) async {
    await pumpFloor(
      tester,
      foldOverrides: const {'rack': false, 'rack:parked': false},
    );

    expect(find.byTooltip('Hide the workers'), findsOneWidget);
    expect(find.byTooltip('Hide the parked sessions'), findsOneWidget);
  });
}

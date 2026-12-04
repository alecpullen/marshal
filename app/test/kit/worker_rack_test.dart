import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('empty WorkerRack renders label and empty message', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 800,
        child: WorkerRack(
          label: 'Workers',
          slots: [],
          hint: 'Click a slot to open in TUI',
        ),
      ),
      width: 900,
    );

    expect(find.text('WORKERS'), findsOneWidget);
    expect(find.text('No active workers'), findsOneWidget);
    expect(find.text('Click a slot to open in TUI'), findsOneWidget);
  });

  testWidgets(
    'populated WorkerRack renders slots with tooltips and handles tap',
    (tester) async {
      var taps = 0;
      await pumpKit(
        tester,
        SizedBox(
          width: 800,
          child: WorkerRack(
            label: 'Workers',
            hint: 'Click a slot to open in TUI',
            slots: [
              RackSlotData(
                slotCode: 'W1',
                host: 'studio-box',
                role: 'Implementer',
                detail: 'WO-12 · PR #102',
                status: Status.running,
                tooltip: 'marshal attach ag-1 --host studio-box',
                onTap: () => taps++,
              ),
              const RackSlotData(
                slotCode: 'W2',
                host: 'mac-mini',
                role: 'Reviewer',
                detail: 'WO-13 · Waiting',
                status: Status.needsYou,
                tooltip: 'marshal attach ag-2 --host mac-mini',
              ),
            ],
          ),
        ),
        width: 900,
      );

      expect(find.text('W1 · studio-box'), findsOneWidget);
      expect(find.text('Implementer'), findsOneWidget);
      expect(find.text('WO-12 · PR #102'), findsOneWidget);
      expect(
        hasTip(
          tester,
          find.text('Implementer'),
          'marshal attach ag-1 --host studio-box',
        ),
        isTrue,
      );

      await tester.tap(find.text('Implementer'));
      expect(taps, 1);

      final e = tokens();
      final slots = find.descendant(
        of: find.byType(WorkerRack),
        matching: find.byType(Surface),
      );
      // Surface[0] is the WorkerRack outer container; [1] is W1, [2] is W2.
      expect(
        borderColour(decorationUnder(tester, slots.at(1))),
        e.activeBorder,
      );
      expect(borderColour(decorationUnder(tester, slots.at(2))), e.attention);
      expect(find.byType(RunningBar), findsOneWidget);
      expect(
        tester.widget<RunningBar>(find.byType(RunningBar)).tooltip,
        'Implementer running',
      );
    },
  );

  for (final width in [390.0, 800.0, 1440.0]) {
    for (final scale in [1.0, 2.0]) {
      testWidgets(
        'no overflow or horizontal scroll at $width px, scale $scale',
        (tester) async {
          final errors = <FlutterErrorDetails>[];
          final oldHandler = FlutterError.onError;
          FlutterError.onError = (d) => errors.add(d);
          addTearDown(() => FlutterError.onError = oldHandler);

          await pumpKit(
            tester,
            MediaQuery(
              data: MediaQueryData(textScaler: TextScaler.linear(scale)),
              child: SizedBox(
                width: width,
                child: const WorkerRack(
                  label: 'Workers',
                  hint: 'Click a slot to open in TUI',
                  slots: [
                    RackSlotData(
                      slotCode: 'W1',
                      host: 'studio-box',
                      role: 'Implementer',
                      detail: 'WO-12 · PR #102',
                      status: Status.running,
                      tooltip: 'marshal attach ag-1',
                    ),
                    RackSlotData(
                      slotCode: 'W2',
                      host: 'mac-mini',
                      role: 'Reviewer',
                      detail: 'WO-13 · PR #105',
                      status: Status.needsYou,
                      tooltip: 'marshal attach ag-2',
                    ),
                    RackSlotData(
                      slotCode: 'W3',
                      host: 'gpu-01',
                      role: 'Verifier',
                      detail: 'WO-14 · Tests',
                      status: Status.ready,
                      tooltip: 'marshal attach ag-3',
                    ),
                  ],
                ),
              ),
            ),
            width: width + 64,
            height: 1200,
          );

          expect(errors, isEmpty);
          expect(find.byType(Scrollable), findsNothing);
          if (width < Layout.narrow) {
            expect(find.text('Click a slot to open in TUI'), findsNothing);
          } else {
            expect(find.text('Click a slot to open in TUI'), findsOneWidget);
          }
        },
      );
    }
  }
}

import 'package:flutter/rendering.dart';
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

  testWidgets('a slot shows its summary, its age and a progress row each', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 800,
        child: WorkerRack(
          label: 'Workers',
          slots: [
            RackSlotData(
              slotCode: 'W1',
              host: 'studio-box',
              role: 'Implementer',
              detail: 'WO-12',
              status: Status.running,
              tooltip: 'Implementer · file.edit · Todo: write the test',
              summary: 'file.edit',
              route: 'ollama-cloud/deepseek-v4.1-flash:1017',
              age: '2m',
              progress: [
                RackProgressData(label: 'Todos', total: 7, done: 3),
                RackProgressData(label: 'Plan tasks', total: 5),
              ],
            ),
          ],
        ),
      ),
      width: 900,
    );

    expect(find.text('file.edit'), findsOneWidget);
    expect(find.text('ollama-cloud/deepseek-v4.1-flash:1017'), findsOneWidget);
    expect(find.text('2m'), findsOneWidget);
    expect(find.text('Todos 3 of 7'), findsOneWidget);
    // A count that cannot be read says so and draws no bar of zero.
    expect(find.text('Plan tasks unknown'), findsOneWidget);
    expect(find.byType(Segments), findsOneWidget);
    expect(
      tester.widget<Segments>(find.byType(Segments)),
      isA<Segments>()
          .having((s) => s.done, 'done', 3)
          .having((s) => s.total, 'total', 7),
    );
  });

  testWidgets('a long summary is cut to one line inside the slot’s width', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 800,
        child: WorkerRack(
          label: 'Workers',
          slots: [
            RackSlotData(
              slotCode: 'W1',
              host: 'studio-box',
              role: 'Implementer',
              detail: 'WO-12',
              status: Status.running,
              tooltip: 'Implementer',
              summary: 'Running the whole of the integration suite ' * 6,
            ),
          ],
        ),
      ),
      width: 900,
    );

    final card = find.descendant(
      of: find.byType(WorkerRack),
      matching: find.byType(Surface),
    );
    expect(
      tester.getSize(card.at(1)).width,
      lessThanOrEqualTo(Layout.rackSlotMax),
    );
    expect(tester.takeException(), isNull);
  });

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

  testWidgets(
    'a narrow WorkerRack is one full-width row per slot, with its state in a '
    'word and its long lines whole',
    (tester) async {
      const summary =
          'Waiting on you: keep the inspector docked at 1080px and say why';
      const detail =
          'Make the Factory Floor lanes and workers section read well on a '
          'phone, whatever the length of its title';
      var taps = 0;
      await pumpKit(
        tester,
        SizedBox(
          width: 358,
          child: WorkerRack(
            label: 'Workers',
            hint: 'Click a slot to open in TUI',
            slots: [
              RackSlotData(
                slotCode: 'W1',
                host: 'studio-box-under-the-stairs',
                role: 'Implementer',
                detail: detail,
                status: Status.needsYou,
                tooltip: 'marshal attach ag-1',
                summary: summary,
                age: '2m',
                onTap: () => taps++,
              ),
              const RackSlotData(
                slotCode: 'L2',
                host: 'mac-mini',
                role: 'Empty',
                detail: 'Lane 2',
                status: Status.idle,
                stateWord: 'Free',
                tooltip: 'Lane 2 · empty',
              ),
            ],
          ),
        ),
        width: 390,
        height: 900,
      );

      expect(find.text('Click a slot to open in TUI'), findsNothing);
      expect(find.text('Needs you'), findsOneWidget);
      expect(find.text('Free'), findsOneWidget);
      expect(find.text('2m'), findsOneWidget);
      for (final text in [summary, detail]) {
        final paragraph = tester.renderObject<RenderParagraph>(find.text(text));
        expect(paragraph.didExceedMaxLines, isFalse, reason: text);
      }

      final frame = tester.getRect(find.byType(WorkerRack));
      final rows = find.descendant(
        of: find.byType(WorkerRack),
        matching: find.byType(Surface),
      );
      for (final element in rows.evaluate().skip(1)) {
        final r = tester.getRect(find.byWidget(element.widget));
        expect(r.width, frame.width - 2 * Space.s12);
        expect(r.height, greaterThanOrEqualTo(Sizes.touch));
      }

      await tester.tap(find.text('Implementer'));
      expect(taps, 1);
    },
  );
}

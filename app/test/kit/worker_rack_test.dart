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

  group('the children line', () {
    RackSlotData slotWith({
      String? line = '3 subagents: 2 running · 1 done',
      bool open = false,
      List<RackChildData> children = const [],
      VoidCallback? onToggle,
    }) => RackSlotData(
      slotCode: 'W1',
      host: 'studio-box',
      role: 'Implementer',
      detail: 'WO-12',
      status: Status.running,
      tooltip: 'Implementer · WO-12',
      childrenLine: line,
      children: children,
      childrenOpen: open,
      onToggleChildren: onToggle,
    );

    Future<void> pumpSlot(WidgetTester tester, RackSlotData slot) => pumpKit(
      tester,
      SizedBox(
        width: 800,
        child: WorkerRack(label: 'Workers', slots: [slot]),
      ),
      width: 900,
      height: 900,
    );

    testWidgets('closed, it says the counts and discloses nothing', (
      tester,
    ) async {
      var toggles = 0;
      await pumpSlot(
        tester,
        slotWith(
          children: const [
            RackChildData(
              label: 'scout',
              statusWord: 'running',
              tone: RackChildTone.running,
              tooltip: "Open scout's transcript",
            ),
          ],
          onToggle: () => toggles++,
        ),
      );

      expect(find.text('3 subagents: 2 running · 1 done'), findsOneWidget);
      expect(find.text('scout'), findsNothing);

      await tester.tap(find.text('3 subagents: 2 running · 1 done'));
      expect(toggles, 1);
    });

    testWidgets('open, it lists one row a child', (tester) async {
      await pumpSlot(
        tester,
        slotWith(
          open: true,
          onToggle: () {},
          children: [
            RackChildData(
              label: 'scout',
              statusWord: 'running',
              tone: RackChildTone.running,
              tooltip: "Open scout's transcript",
              route: 'gpt-oss:120b · ollama-cloud',
              headline: 'Reading the config loader.',
              onTap: () {},
            ),
            RackChildData(
              label: 'verify',
              statusWord: 'done',
              tone: RackChildTone.done,
              tooltip: "Open verify's transcript",
              integration: 'merged',
            ),
          ],
        ),
      );

      expect(find.text('scout'), findsOneWidget);
      expect(find.text('verify'), findsOneWidget);
      // A finished child says what became of its work, in the design's words.
      expect(find.text('merged'), findsOneWidget);
      expect(find.text('Reading the config loader.'), findsOneWidget);
    });

    testWidgets('a failed child is drawn in the error tint', (tester) async {
      await pumpSlot(
        tester,
        slotWith(
          open: true,
          onToggle: () {},
          children: const [
            RackChildData(
              label: 'docs',
              statusWord: 'failed',
              tone: RackChildTone.error,
              tooltip: 'Its transcript is no longer kept',
            ),
          ],
        ),
      );

      expect(styleOf(tester, 'failed').color, tokens().err);
    });

    testWidgets('every row says what hovering it does, or why it cannot', (
      tester,
    ) async {
      await pumpSlot(
        tester,
        slotWith(
          open: true,
          onToggle: () {},
          children: [
            RackChildData(
              label: 'scout',
              statusWord: 'running',
              tone: RackChildTone.running,
              tooltip: "Open scout's transcript",
              onTap: () {},
            ),
            RackChildData(
              label: 'docs',
              statusWord: 'failed',
              tone: RackChildTone.error,
              tooltip: "This subagent's transcript is no longer kept",
            ),
          ],
        ),
      );

      expect(
        hasTip(tester, find.text('scout'), "Open scout's transcript"),
        isTrue,
      );
      expect(
        hasTip(
          tester,
          find.text('docs'),
          "This subagent's transcript is no longer kept",
        ),
        isTrue,
      );
    });

    testWidgets('a worker with no children draws no line', (tester) async {
      await pumpSlot(tester, slotWith(line: null));

      expect(find.textContaining('subagent'), findsNothing);
    });

    testWidgets('children fill no lane and add no slot', (tester) async {
      await pumpKit(
        tester,
        SizedBox(
          width: 800,
          child: WorkerRack(
            label: 'Lanes & workers',
            slots: [
              const RackSlotData(
                slotCode: 'L01',
                host: 'studio-box',
                role: 'Empty',
                detail: 'Lane 1',
                status: Status.idle,
                tooltip: 'Lane 1 · empty',
              ),
              slotWith(
                open: true,
                onToggle: () {},
                children: const [
                  RackChildData(
                    label: 'a',
                    statusWord: 'running',
                    tone: RackChildTone.running,
                    tooltip: 'a',
                  ),
                  RackChildData(
                    label: 'b',
                    statusWord: 'running',
                    tone: RackChildTone.running,
                    tooltip: 'b',
                  ),
                  RackChildData(
                    label: 'c',
                    statusWord: 'running',
                    tone: RackChildTone.running,
                    tooltip: 'c',
                  ),
                ],
              ),
            ],
          ),
        ),
        width: 900,
        height: 900,
      );

      // Three running children do not fill the lane: the empty lane is still
      // empty, and there is one card per slot, not one per child.
      final cards = find.descendant(
        of: find.byType(WorkerRack),
        matching: find.byType(Surface),
      );
      expect(cards, findsNWidgets(3));
      expect(
        borderColour(decorationUnder(tester, cards.at(1))),
        tokens().border,
      );
    });

    testWidgets('the compact rack says the counts and opens them too', (
      tester,
    ) async {
      // Below Layout.narrow the rack is a list of full-width rows, not tiles.
      // The children are part of the worker's card in either layout: the
      // disclosure is not a wide-layout extra.
      await pumpKit(
        tester,
        SizedBox(
          width: 358,
          child: WorkerRack(
            label: 'Workers',
            slots: [
              slotWith(
                open: true,
                onToggle: () {},
                children: const [
                  RackChildData(
                    label: 'scout',
                    statusWord: 'running',
                    tone: RackChildTone.running,
                    tooltip: "Open scout's transcript",
                  ),
                ],
              ),
            ],
          ),
        ),
        width: 390,
        height: 900,
      );

      expect(find.text('3 subagents: 2 running · 1 done'), findsOneWidget);
      expect(find.text('scout'), findsOneWidget);
    });
  });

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

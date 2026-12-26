import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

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
          groups: [RackGroupData(slots: [])],
          hint: 'Click a slot to open in TUI',
        ),
      ),
      width: 900,
    );

    expect(find.text('Workers'), findsOneWidget);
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
            groups: [
              RackGroupData(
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
            ],
          ),
        ),
        width: 900,
      );

      expect(find.text('studio-box'), findsOneWidget);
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
      // A running worker is its dot and tint: no bar is drawn for it.
      expect(find.byType(RunningBar), findsNothing);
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
          groups: [
            RackGroupData(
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
          ],
        ),
      ),
      width: 900,
    );

    expect(find.text('file.edit'), findsOneWidget);
    expect(
      find.text('studio-box · ollama-cloud/deepseek-v4.1-flash:1017'),
      findsOneWidget,
    );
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
          groups: [
            RackGroupData(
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
                  groups: [
                    RackGroupData(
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
        child: WorkerRack(
          label: 'Workers',
          groups: [
            RackGroupData(slots: [slot]),
          ],
        ),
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
            groups: [
              RackGroupData(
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
            groups: [
              RackGroupData(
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
            groups: [
              RackGroupData(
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

  group('the collapsible rack', () {
    RackSlotData lane(int n, {bool free = false}) => RackSlotData(
      slotCode: 'L$n',
      laneNumber: n,
      host: 'studio-box',
      role: free ? 'Empty' : 'Order $n',
      detail: 'Lane $n',
      status: free ? Status.idle : Status.running,
      stateWord: free ? 'Free' : '',
      tooltip: 'Lane $n',
      lane: true,
    );

    RackSlotData worker(
      String role, {
      Status status = Status.running,
      VoidCallback? onTap,
    }) => RackSlotData(
      slotCode: 'S01',
      host: 'studio-box',
      role: role,
      detail: 'Item of $role',
      status: status,
      tooltip: '$role tooltip',
      summary: 'file.edit',
      onTap: onTap,
    );

    RackSlotData parked(String role, {VoidCallback? onTap, Status? status}) =>
        RackSlotData(
          slotCode: 'S09',
          host: 'studio-box',
          role: role,
          detail: 'Parked item of $role',
          status: status ?? Status.idle,
          tooltip: '$role parked tooltip',
          summary: 'Parked · transcript saved',
          parked: true,
          onTap: onTap,
        );

    Future<void> pumpRack(
      WidgetTester tester, {
      bool open = false,
      bool parkedOpen = false,
      VoidCallback? onToggle,
      VoidCallback? onToggleParked,
      List<RackGroupData>? groups,
      double width = 900,
    }) => pumpKit(
      tester,
      SizedBox(
        width: width - 64,
        child: WorkerRack(
          label: 'Workers',
          summary: '2 of 2 lanes busy · 1 running · 2 parked',
          open: open,
          onToggle: onToggle ?? () {},
          parkedOpen: parkedOpen,
          onToggleParked: onToggleParked ?? () {},
          hint: 'Click a worker',
          groups:
              groups ??
              [
                RackGroupData(
                  slots: [
                    lane(1),
                    lane(2, free: true),
                    worker('Implementer'),
                    parked('Reviewer'),
                    parked('Verifier'),
                  ],
                ),
              ],
        ),
      ),
      width: width,
      height: 900,
    );

    testWidgets('closed, it is one line: the label and its summary', (
      tester,
    ) async {
      await pumpRack(tester);

      expect(find.text('Workers'), findsOneWidget);
      expect(
        find.text('2 of 2 lanes busy · 1 running · 2 parked'),
        findsOneWidget,
      );
      expect(find.text('Implementer'), findsNothing);
      expect(find.text('Order 1'), findsNothing);
      expect(find.text('Reviewer'), findsNothing);
      expect(find.text('2 parked'), findsNothing);
      expect(find.text('Click a worker'), findsNothing);
      // One line: the rack is no taller than a row, not the strip it was.
      expect(tester.getSize(find.byType(WorkerRack)).height, lessThan(60));
    });

    testWidgets('its line has a tooltip and opens the rack on a tap', (
      tester,
    ) async {
      var toggles = 0;
      await pumpRack(tester, onToggle: () => toggles++);

      expect(hasTip(tester, find.text('Workers'), 'Show the workers'), isTrue);
      await tester.tap(find.text('Workers'));
      expect(toggles, 1);
      await tester.tap(find.text('2 of 2 lanes busy · 1 running · 2 parked'));
      expect(toggles, 2);
    });

    testWidgets('open, it says how to close it and shows the workers', (
      tester,
    ) async {
      await pumpRack(tester, open: true);

      expect(hasTip(tester, find.text('Workers'), 'Hide the workers'), isTrue);
      expect(find.text('Implementer'), findsOneWidget);
      expect(find.text('Click a worker'), findsOneWidget);
    });

    testWidgets('lanes come before workers with none, then the parked', (
      tester,
    ) async {
      await pumpRack(tester, open: true);

      final lane = tester.getTopLeft(find.text('L1')).dy;
      final worker = tester.getTopLeft(find.text('Implementer')).dy;
      final group = tester.getTopLeft(find.text('2 parked')).dy;
      expect(lane, lessThan(worker));
      expect(worker, lessThan(group));
      expect(find.text('Free'), findsOneWidget);
    });

    testWidgets('a lane with a worker is one row', (tester) async {
      await pumpKit(
        tester,
        SizedBox(
          width: 800,
          child: WorkerRack(
            label: 'Workers',
            groups: [
              RackGroupData(
                slots: [
                  RackSlotData(
                    slotCode: 'L1',
                    laneNumber: 1,
                    host: 'studio-box',
                    role: 'WO-12 · Rack collapse',
                    detail: 'Implementer · Ollama Cloud',
                    status: Status.running,
                    tooltip: 'Lane 1 · WO-12',
                    age: '2m',
                    summary: 'file.edit',
                    progress: const [
                      RackProgressData(label: 'Todos', total: 3, done: 1),
                    ],
                  ),
                ],
              ),
            ],
          ),
        ),
        width: 900,
      );

      expect(find.text('L1'), findsOneWidget);
      expect(find.text('WO-12 · Rack collapse'), findsOneWidget);
      expect(find.text('Implementer · Ollama Cloud'), findsOneWidget);
      expect(find.text('Todos 1 of 3'), findsOneWidget);
      // One row: no second card for the worker.
      expect(
        find.descendant(
          of: find.byType(WorkerRack),
          matching: find.byType(Press),
        ),
        findsOneWidget,
      );
    });

    testWidgets('a held lane says why it is held', (tester) async {
      await pumpKit(
        tester,
        SizedBox(
          width: 800,
          child: WorkerRack(
            label: 'Workers',
            groups: [
              RackGroupData(
                slots: [
                  RackSlotData(
                    slotCode: 'L2',
                    laneNumber: 2,
                    host: 'studio-box',
                    role: 'WO-13 · Decision',
                    detail: 'Holds its lane, waiting for you',
                    status: Status.needsYou,
                    tooltip: 'Lane 2 · WO-13',
                    onTap: () {},
                  ),
                ],
              ),
            ],
          ),
        ),
        width: 900,
      );

      expect(find.text('L2'), findsOneWidget);
      expect(find.text('WO-13 · Decision'), findsOneWidget);
      expect(find.text('Holds its lane, waiting for you'), findsOneWidget);
    });

    testWidgets('a second host has a heading and its notes', (tester) async {
      await pumpKit(
        tester,
        SizedBox(
          width: 800,
          child: WorkerRack(
            label: 'Workers',
            groups: const [
              RackGroupData(
                name: 'studio-box',
                facts: '2 lanes · 1 held',
                notes: ['Reachable'],
                slots: [],
              ),
              RackGroupData(
                name: 'mac-mini',
                facts: '1 lane · 1 held',
                notes: [
                  'Unreachable since 09:12',
                  'no capacity reported',
                ],
                lost: true,
                slots: [],
              ),
            ],
          ),
        ),
        width: 900,
      );

      expect(find.text('studio-box'), findsOneWidget);
      expect(find.text('mac-mini'), findsOneWidget);
      expect(find.text('2 lanes · 1 held'), findsOneWidget);
      expect(find.text('1 lane · 1 held'), findsOneWidget);
      expect(find.text('Unreachable since 09:12'), findsOneWidget);
      expect(find.text('no capacity reported'), findsOneWidget);
      expect(
        styleOf(tester, 'Unreachable since 09:12').color,
        tokens().err,
      );
      expect(styleOf(tester, 'no capacity reported').color, tokens().muted);
    });

    testWidgets('the parked group is closed, counted and tipped', (
      tester,
    ) async {
      var toggles = 0;
      await pumpRack(tester, open: true, onToggleParked: () => toggles++);

      expect(find.text('2 parked'), findsOneWidget);
      expect(find.text('Reviewer'), findsNothing);
      expect(find.text('Verifier'), findsNothing);
      expect(
        hasTip(tester, find.text('2 parked'), 'Show the parked agents'),
        isTrue,
      );

      await tester.tap(find.text('2 parked'));
      expect(toggles, 1);
    });

    testWidgets('opened, the parked group lists a line a session', (
      tester,
    ) async {
      var taps = 0;
      await pumpRack(
        tester,
        open: true,
        parkedOpen: true,
        groups: [
          RackGroupData(
            slots: [
              worker('Implementer'),
              parked('Reviewer', onTap: () => taps++),
              parked('Verifier', status: Status.needsYou),
            ],
          ),
        ],
      );

      expect(
        hasTip(tester, find.text('2 parked'), 'Hide the parked agents'),
        isTrue,
      );
      expect(find.text('Reviewer'), findsOneWidget);
      expect(find.text('Parked item of Reviewer'), findsOneWidget);
      // The summary every parked worker shares is not repeated on each row.
      expect(find.text('Parked · transcript saved'), findsNothing);
      // A parked worker whose item needs the person says so, in a word.
      expect(find.text('Needs you'), findsOneWidget);
      expect(
        hasTip(tester, find.text('Reviewer'), 'Reviewer parked tooltip'),
        isTrue,
      );

      await tester.tap(find.text('Reviewer'));
      expect(taps, 1);
    });

    testWidgets('a rack with nothing parked draws no parked group', (
      tester,
    ) async {
      await pumpRack(
        tester,
        open: true,
        groups: [
          RackGroupData(slots: [worker('Implementer')]),
        ],
      );

      expect(find.byTooltip('Show the parked agents'), findsNothing);
      expect(find.text('2 parked'), findsNothing);
    });

    testWidgets('closed, it shows a dot only when a worker needs the person', (
      tester,
    ) async {
      await pumpRack(
        tester,
        groups: [
          RackGroupData(
            slots: [worker('Implementer', status: Status.needsYou)],
          ),
        ],
      );
      expect(find.byTooltip('A worker needs you'), findsOneWidget);

      await pumpRack(
        tester,
        groups: [
          RackGroupData(slots: [worker('Implementer')]),
        ],
      );
      expect(find.byTooltip('A worker needs you'), findsNothing);
      expect(find.byTooltip('A worker failed'), findsNothing);
    });

    testWidgets('a rack with no toggle is always open and has no chevron', (
      tester,
    ) async {
      await pumpKit(
        tester,
        SizedBox(
          width: 800,
          child: WorkerRack(
            label: 'Workers',
            groups: [
              RackGroupData(slots: [worker('Implementer')]),
            ],
          ),
        ),
        width: 900,
      );

      expect(find.text('Implementer'), findsOneWidget);
      expect(find.byTooltip('Hide the workers'), findsNothing);
    });

    for (final width in [390.0, 900.0]) {
      testWidgets('an open rack with a parked group fits at $width', (
        tester,
      ) async {
        await pumpRack(
          tester,
          open: true,
          parkedOpen: true,
          width: width + 64,
          groups: [
            RackGroupData(
              slots: [
                lane(1),
                lane(2, free: true),
                worker('Implementer'),
                for (var i = 0; i < 12; i++) parked('Reviewer $i'),
              ],
            ),
          ],
        );

        expect(tester.takeException(), isNull);
        expect(find.byType(Scrollable), findsNothing);
      });
    }
  });
}

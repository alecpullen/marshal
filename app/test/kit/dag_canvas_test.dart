import 'package:flutter/gestures.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  List<DagNodeData> sampleNodes({VoidCallback? onOpenFirst}) => [
    DagNodeData(
      id: 'n1',
      badge: 'PR #101',
      title: 'Token elevations',
      status: Status.ready,
      layer: 0,
      index: 0,
      workerLabel: 'impl · studio-box',
      metricLabel: '4m',
      chain: const {'n1', 'n2', 'n3', 'n4'},
      onOpen: onOpenFirst,
    ),
    const DagNodeData(
      id: 'n2',
      badge: 'PR #102',
      title: 'Floor kit primitives',
      status: Status.running,
      layer: 1,
      index: 0,
      workerLabel: 'impl · studio-box',
      metricLabel: '2m',
      chain: {'n1', 'n2', 'n4'},
    ),
    const DagNodeData(
      id: 'n3',
      badge: 'PR #103',
      title: 'Model projections',
      status: Status.needsYou,
      layer: 1,
      index: 1,
      workerLabel: 'reviewer · mac-mini',
      metricLabel: 'waiting',
      chain: {'n1', 'n3'},
    ),
    const DagNodeData(
      id: 'n4',
      badge: 'PR #104',
      title: 'Ship gate',
      status: Status.idle,
      layer: 2,
      index: 0,
      workerLabel: 'queued',
      metricLabel: '—',
      statusWord: 'Waiting for a lane',
      chain: {'n1', 'n2', 'n4'},
    ),
  ];

  const sampleEdges = [
    DagEdgeData(from: 'n1', to: 'n2', status: Status.ready, tracks: [0]),
    DagEdgeData(from: 'n1', to: 'n3', status: Status.needsYou, tracks: [1]),
    DagEdgeData(from: 'n2', to: 'n4', status: Status.running, tracks: [0]),
  ];

  testWidgets('empty DagCanvas renders centered empty message', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 800,
        child: DagCanvas(nodes: [], edges: []),
      ),
      width: 900,
    );

    expect(
      find.text('Select a work item to inspect its pipeline'),
      findsOneWidget,
    );
    expect(find.byType(Dot), findsNothing);
  });

  testWidgets('layers sit left to right and every node states its status', (
    tester,
  ) async {
    var opens = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 900,
        child: DagCanvas(
          nodes: sampleNodes(onOpenFirst: () => opens++),
          edges: sampleEdges,
        ),
      ),
      width: 1000,
    );

    final n1 = tester.getTopLeft(find.text('Token elevations'));
    final n2 = tester.getTopLeft(find.text('Floor kit primitives'));
    final n3 = tester.getTopLeft(find.text('Model projections'));
    final n4 = tester.getTopLeft(find.text('Ship gate'));

    expect(n2.dx, greaterThan(n1.dx));
    expect(n3.dx, closeTo(n2.dx, 0.01));
    expect(n3.dy, greaterThan(n2.dy));
    expect(n4.dx, greaterThan(n2.dx));

    // A node's status reads in words, beside its dot: the caller's own word
    // where it gave one, the status's word otherwise.
    expect(find.text('Waiting for a lane'), findsOneWidget);
    expect(find.text('Running'), findsOneWidget);
    expect(find.text('Needs you'), findsOneWidget);

    // Conduits + dot grid painted.
    final painters = tester
        .widgetList<CustomPaint>(
          find.descendant(
            of: find.byType(DagCanvas),
            matching: find.byType(CustomPaint),
          ),
        )
        .where((p) => p.painter != null);
    expect(painters.length, greaterThanOrEqualTo(2));

    // Opening stays on the node's own open control.
    final open = find
        .ancestor(
          of: find.byIcon(Glyphs.arrow_up_right),
          matching: find.byType(IconBtn),
        )
        .first;
    await tester.tap(open);
    expect(opens, 1);
  });

  testWidgets('a tap highlights the chain and fades the rest', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 900,
        child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
      ),
      width: 1000,
    );

    // Nothing selected: no node is faded.
    expect(
      find.ancestor(
        of: find.text('Model projections'),
        matching: find.byType(Opacity),
      ),
      findsNothing,
    );

    // The card's tooltip says what a tap does.
    expect(
      hasTip(tester, find.text('Floor kit primitives'), 'Highlight its chain'),
      isTrue,
    );

    // Tapping n2 focuses its chain: n1, n2 and n4 stay, its sibling n3 fades.
    await tester.tap(find.text('Floor kit primitives'));
    await tester.pump();
    expect(
      find.ancestor(
        of: find.text('Model projections'),
        matching: find.byType(Opacity),
      ),
      findsOneWidget,
    );
    expect(
      find.ancestor(
        of: find.text('Token elevations'),
        matching: find.byType(Opacity),
      ),
      findsNothing,
    );
    expect(
      hasTip(tester, find.text('Floor kit primitives'), 'Clear this chain'),
      isTrue,
    );

    // Tapping it again clears the chain.
    await tester.tap(find.text('Floor kit primitives'));
    await tester.pump();
    expect(
      find.ancestor(
        of: find.text('Model projections'),
        matching: find.byType(Opacity),
      ),
      findsNothing,
    );

    // Tapping the background clears it too.
    await tester.tap(find.text('Floor kit primitives'));
    await tester.pump();
    expect(
      find.ancestor(
        of: find.text('Model projections'),
        matching: find.byType(Opacity),
      ),
      findsOneWidget,
    );
    await tester.tapAt(
      tester.getTopLeft(find.byType(DagCanvas)) + const Offset(36, 166),
    );
    await tester.pump();
    expect(
      find.ancestor(
        of: find.text('Model projections'),
        matching: find.byType(Opacity),
      ),
      findsNothing,
    );
  });

  testWidgets('a selected node keeps its selected border', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 900,
        child: DagCanvas(
          nodes: [...sampleNodes()]
              .map((n) => n.id == 'n1' ? _selected(n) : n)
              .toList(),
          edges: sampleEdges,
        ),
      ),
      width: 1000,
    );

    expect(
      borderColour(
        decorationUnder(
          tester,
          find
              .ancestor(
                of: find.text('Token elevations'),
                matching: find.byType(Surface),
              )
              .first,
        ),
      ),
      e.accent,
    );
  });

  for (final width in [390.0, 800.0, 1440.0]) {
    for (final scale in [1.0, 2.0]) {
      testWidgets(
        'no overflow at $width px, scale $scale, and no sideways scroll '
        'while the columns fit',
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
                child: DagCanvas(
                  nodes: sampleNodes(),
                  edges: sampleEdges,
                  selected: 'n2',
                ),
              ),
            ),
            width: width + 64,
            height: 1200,
          );

          expect(errors, isEmpty);
          expect(find.byType(Scrollable), findsNothing);
        },
      );
    }
  }

  testWidgets('each gap is its own width, and an edge runs on its track', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 900,
        child: DagCanvas(
          nodes: [
            DagNodeData(
              id: 'a',
              badge: 'PR #1',
              title: 'Base',
              status: Status.ready,
              layer: 0,
              index: 0,
              workerLabel: '',
              metricLabel: '',
            ),
            DagNodeData(
              id: 'b',
              badge: 'PR #2',
              title: 'First',
              status: Status.ready,
              layer: 1,
              index: 0,
              workerLabel: '',
              metricLabel: '',
            ),
            DagNodeData(
              id: 'c',
              badge: 'PR #3',
              title: 'Second',
              status: Status.ready,
              layer: 1,
              index: 1,
              workerLabel: '',
              metricLabel: '',
            ),
          ],
          edges: [
            DagEdgeData(from: 'a', to: 'b', status: Status.ready, tracks: [0]),
            DagEdgeData(from: 'a', to: 'c', status: Status.ready, tracks: [1]),
          ],
          // The first gap carries two tracks; the second carries none, and
          // the trailing gap is nothing.
          gaps: [Space.s24 + Space.s8 * 2, Space.s24, 0],
        ),
      ),
      width: 1000,
    );

    // 900 wide less the padding, two gaps of 56 and 24: columns stay 200 wide
    // and sit 256 apart.
    final a = tester.getTopLeft(find.text('Base'));
    final b = tester.getTopLeft(find.text('First'));
    expect(
      b.dx - a.dx,
      closeTo(Layout.dagNodeWidth + Space.s24 + Space.s8 * 2, 0.01),
    );
  });

  testWidgets('columns that do not fit at their least width pan in the frame', (
    tester,
  ) async {
    List<DagNodeData> chain(int columns) => [
      for (var c = 0; c < columns; c++)
        DagNodeData(
          id: 'n$c',
          badge: 'PR #$c',
          title: 'Order $c',
          status: Status.ready,
          layer: c,
          index: 0,
          workerLabel: '',
          metricLabel: '',
        ),
    ];
    List<DagEdgeData> links(int columns) => [
      for (var c = 1; c < columns; c++)
        DagEdgeData(from: 'n${c - 1}', to: 'n$c', status: Status.ready),
    ];

    // Five columns at their least width need more than 800 holds.
    await pumpKit(
      tester,
      SizedBox(
        width: 800,
        child: DagCanvas(nodes: chain(5), edges: links(5)),
      ),
      width: 864,
    );

    // The frame pans the graph itself, so the screen never carries a sideways
    // scrollable (design-system.md §4).
    expect(find.byType(Scrollable), findsNothing);
    final tips = tester
        .widgetList<IconBtn>(find.byType(IconBtn))
        .map((button) => button.tooltip)
        .toList();
    expect(tips, contains('Show the columns to the right'));
    final start = tester.getTopLeft(find.text('Order 0')).dx;

    // A chevron pans the frame; then the other side says there is more back.
    await tester.tap(
      find.byWidgetPredicate(
        (w) => w is IconBtn && w.tooltip == 'Show the columns to the right',
      ),
    );
    await tester.pump();
    final after = tester
        .widgetList<IconBtn>(find.byType(IconBtn))
        .map((button) => button.tooltip)
        .toList();
    expect(after, contains('Show the columns to the left'));
    expect(find.byType(Scrollable), findsNothing);

    // The first column has moved left by the chevron's page — one column at
    // its least width and one gap — and the graph is clipped at the frame's
    // edge rather than drawn outside it.
    expect(
      tester.getTopLeft(find.text('Order 0')).dx,
      closeTo(start - (Layout.dagNodeMinWidth + Space.s24), 1),
    );

    // Three columns fit, so nothing pans.
    await pumpKit(
      tester,
      SizedBox(
        width: 800,
        child: DagCanvas(nodes: chain(3), edges: links(3)),
      ),
      width: 864,
    );
    expect(find.byType(Scrollable), findsNothing);
    final fitted = tester
        .widgetList<IconBtn>(find.byType(IconBtn))
        .map((button) => button.tooltip)
        .toList();
    expect(fitted, isNot(contains('Show the columns to the right')));
    expect(fitted, isNot(contains('Show the columns to the left')));
  });

  testWidgets('a drag pans the frame, and a wheel pans it too', (tester) async {
    List<DagNodeData> chain(int columns) => [
      for (var c = 0; c < columns; c++)
        DagNodeData(
          id: 'n$c',
          badge: 'PR #$c',
          title: 'Order $c',
          status: Status.ready,
          layer: c,
          index: 0,
          workerLabel: '',
          metricLabel: '',
        ),
    ];
    List<DagEdgeData> links(int columns) => [
      for (var c = 1; c < columns; c++)
        DagEdgeData(from: 'n${c - 1}', to: 'n$c', status: Status.ready),
    ];

    await pumpKit(
      tester,
      SizedBox(
        width: 800,
        child: DagCanvas(nodes: chain(5), edges: links(5)),
      ),
      width: 864,
    );
    final start = tester.getTopLeft(find.text('Order 0'));

    // A drag to the left moves the graph that way inside its frame. The drag
    // recognizer spends its first step on the drag slop, so the second step is
    // the one that pans: 100.
    final drag = await tester.startGesture(
      tester.getCenter(find.text('Order 1')),
      kind: PointerDeviceKind.mouse,
    );
    await drag.moveBy(const Offset(-20, 0));
    await drag.moveBy(const Offset(-100, 0));
    await drag.up();
    await tester.pumpAndSettle();
    expect(
      tester.getTopLeft(find.text('Order 0')).dx,
      closeTo(start.dx - 100, 1),
    );
    expect(find.byType(Scrollable), findsNothing);

    // A horizontal wheel does the same, over the frame.
    final pointer = TestPointer(1, PointerDeviceKind.trackpad);
    await tester.sendEventToBinding(
      pointer.hover(tester.getCenter(find.text('Order 1'))),
    );
    await tester.sendEventToBinding(pointer.scroll(const Offset(60, 0)));
    await tester.pumpAndSettle();
    expect(
      tester.getTopLeft(find.text('Order 0')).dx,
      closeTo(start.dx - 160, 1),
    );

    // The frame never pans past its ends: a drag back past the start leaves
    // the first column where it started.
    final back = await tester.startGesture(
      tester.getCenter(find.text('Order 1')),
      kind: PointerDeviceKind.mouse,
    );
    await back.moveBy(const Offset(20, 0));
    await back.moveBy(const Offset(4000, 0));
    await back.up();
    await tester.pumpAndSettle();
    expect(tester.getTopLeft(find.text('Order 0')).dx, closeTo(start.dx, 1));
  });

  testWidgets('the narrow chain follows Layout.narrow, not the inner width', (
    tester,
  ) async {
    // At a window 780 wide the canvas's inner width is under 760 after its
    // padding, but the window is not narrow: it draws the layered graph, the
    // same answer the Floor's rows give when a tap opens an item.
    await pumpKit(
      tester,
      SizedBox(
        width: 700,
        child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
      ),
      width: 780,
      height: 900,
    );
    expect(find.text('Pick an item to see its chain'), findsNothing);
    expect(find.text('Token elevations'), findsOneWidget);

    // At a window 740 wide it is narrow, and draws one item's chain or says
    // to pick one.
    await pumpKit(
      tester,
      SizedBox(
        width: 660,
        child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
      ),
      width: 740,
      height: 900,
    );
    expect(find.text('Pick an item to see its chain'), findsOneWidget);
    expect(find.text('Token elevations'), findsNothing);
  });

  testWidgets('below narrow, the canvas draws one chain or says to pick one', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: Layout.phone,
        child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
      ),
      width: Layout.phone,
      height: 1200,
    );
    expect(find.text('Pick an item to see its chain'), findsOneWidget);
    expect(find.text('Token elevations'), findsNothing);

    await pumpKit(
      tester,
      SizedBox(
        width: Layout.phone,
        child: DagCanvas(
          nodes: sampleNodes(),
          edges: sampleEdges,
          selected: 'n2',
        ),
      ),
      width: Layout.phone,
      height: 1200,
    );

    // n2's chain: n1 above it, n2 itself, then n4 below; its sibling n3 is
    // not in the chain.
    final n1 = tester.getTopLeft(find.text('Token elevations'));
    final n2 = tester.getTopLeft(find.text('Floor kit primitives'));
    final n4 = tester.getTopLeft(find.text('Ship gate'));
    expect(n1.dy, lessThan(n2.dy));
    expect(n2.dy, lessThan(n4.dy));
    expect(find.text('Model projections'), findsNothing);
  });

  testWidgets('running node displays RunningBar with badge tooltip', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 900,
        child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
      ),
      width: 1000,
    );

    expect(find.byType(RunningBar), findsOneWidget);
    final bar = tester.widget<RunningBar>(find.byType(RunningBar));
    expect(bar.tooltip, 'PR #102 running');
  });

  testWidgets('active conduits animate and respect reduced motion', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 900,
        child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
      ),
      width: 1000,
    );
    expect(tester.hasRunningAnimations, isTrue);

    await pumpKit(
      tester,
      SizedBox(
        width: 900,
        child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
      ),
      width: 1000,
      reduceMotion: true,
    );
    expect(tester.hasRunningAnimations, isFalse);

    // Non-running DAG has no running animations even with motion enabled.
    await pumpKit(
      tester,
      const SizedBox(
        width: 900,
        child: DagCanvas(
          nodes: [
            DagNodeData(
              id: 'a',
              badge: 'PR #1',
              title: 'Done',
              status: Status.ready,
              layer: 0,
              index: 0,
              workerLabel: 'impl',
              metricLabel: '1m',
            ),
            DagNodeData(
              id: 'b',
              badge: 'PR #2',
              title: 'Next',
              status: Status.idle,
              layer: 1,
              index: 0,
              workerLabel: 'queued',
              metricLabel: '—',
            ),
          ],
          edges: [DagEdgeData(from: 'a', to: 'b', status: Status.ready)],
        ),
      ),
      width: 1000,
    );
    // A CutText settles its tooltip on the frame after its first layout.
    await tester.pump();
    expect(tester.hasRunningAnimations, isFalse);
  });

  testWidgets('hovering an unselected node still offers to select its chain', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 900,
        child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
      ),
      width: 1000,
    );

    // A hover highlights the chain, but the tooltip words what a tap does:
    // the node is not selected, so a tap will select its chain.
    await hover(tester, find.text('Floor kit primitives'));
    expect(
      hasTip(tester, find.text('Floor kit primitives'), 'Highlight its chain'),
      isTrue,
    );
  });
}

DagNodeData _selected(DagNodeData node) => DagNodeData(
  id: node.id,
  badge: node.badge,
  title: node.title,
  status: node.status,
  layer: node.layer,
  index: node.index,
  workerLabel: node.workerLabel,
  metricLabel: node.metricLabel,
  statusWord: node.statusWord,
  chain: node.chain,
  selected: true,
  onOpen: node.onOpen,
);

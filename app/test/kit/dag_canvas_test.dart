import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  List<DagNodeData> sampleNodes({VoidCallback? onTapFirst}) => [
    DagNodeData(
      id: 'n1',
      badge: 'PR #101',
      title: 'Token elevations',
      status: Status.ready,
      layer: 0,
      index: 0,
      workerLabel: 'impl · studio-box',
      metricLabel: '4m',
      onTap: onTapFirst,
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
      selected: true,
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
    ),
  ];

  const sampleEdges = [
    DagEdgeData(from: 'n1', to: 'n2', status: Status.ready),
    DagEdgeData(from: 'n1', to: 'n3', status: Status.needsYou),
    DagEdgeData(from: 'n2', to: 'n4', status: Status.running),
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
      find.text('Select a work order to inspect its pipeline'),
      findsOneWidget,
    );
    expect(find.byType(Dot), findsNothing);
  });

  testWidgets(
    'multi-layer DAG positions layers left to right and paints conduits',
    (tester) async {
      var taps = 0;
      await pumpKit(
        tester,
        SizedBox(
          width: 900,
          child: DagCanvas(
            nodes: sampleNodes(onTapFirst: () => taps++),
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

      // Selected node borders in accent.
      final selectedSurface = tester
          .widgetList<Surface>(find.byType(Surface))
          .where((s) => s.level == SurfaceLevel.card)
          .elementAt(1);
      expect(selectedSurface.tone, SurfaceTone.selected);
      expect(
        borderColour(
          decorationUnder(
            tester,
            find
                .ancestor(
                  of: find.text('Floor kit primitives'),
                  matching: find.byType(Surface),
                )
                .first,
          ),
        ),
        e.accent,
      );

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

      await tester.tap(find.text('Token elevations'));
      expect(taps, 1);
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
                child: DagCanvas(nodes: sampleNodes(), edges: sampleEdges),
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
    expect(tester.hasRunningAnimations, isFalse);
  });
}

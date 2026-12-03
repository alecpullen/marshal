import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets(
    'empty bay shows ordinal, uppercased label, count, and empty text',
    (tester) async {
      await pumpKit(
        tester,
        const SizedBox(
          width: 280,
          child: PipelineBay(
            ordinal: '01',
            label: 'Intake',
            count: 0,
            children: [],
          ),
        ),
      );

      expect(find.text('01'), findsOneWidget);
      expect(find.text('INTAKE'), findsOneWidget);
      expect(find.text('0'), findsOneWidget);
      expect(find.text('Nothing in this station'), findsOneWidget);
      expect(styleOf(tester, '01'), e.monoSmall.tint(e.accent));

      final surface = tester.widget<Surface>(find.byType(Surface));
      expect(surface.level, SurfaceLevel.surface);
    },
  );

  testWidgets('populated bay renders children with gaps', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 280,
        child: PipelineBay(
          ordinal: '02',
          label: 'Build',
          count: 2,
          children: [
            OrderCard(
              code: 'WO-12',
              project: 'marshal',
              title: 'Add Factory Floor kit',
              status: Status.running,
              doneSteps: 2,
              totalSteps: 4,
              progressLabel: '2/4 steps',
              summaryLabel: 'Implementer running',
              onTap: () {},
            ),
            OrderCard(
              code: 'WO-13',
              project: 'web',
              title: 'Wire bridge tests',
              status: Status.needsYou,
              doneSteps: 1,
              totalSteps: 3,
              progressLabel: '1/3 PRs',
              summaryLabel: 'Needs decision',
              summaryStatus: Status.needsYou,
              onTap: () {},
            ),
          ],
        ),
      ),
    );

    expect(find.text('Nothing in this station'), findsNothing);
    expect(find.byType(OrderCard), findsNWidgets(2));
    final first = tester.getBottomLeft(find.byType(OrderCard).first);
    final second = tester.getTopLeft(find.byType(OrderCard).last);
    expect(second.dy - first.dy, closeTo(Space.s8, 0.01));
  });

  testWidgets('bay handles 2x text scale without overflow', (tester) async {
    final errors = <FlutterErrorDetails>[];
    final oldHandler = FlutterError.onError;
    FlutterError.onError = (d) => errors.add(d);
    addTearDown(() => FlutterError.onError = oldHandler);

    await pumpKit(
      tester,
      MediaQuery(
        data: const MediaQueryData(textScaler: TextScaler.linear(2.0)),
        child: SizedBox(
          width: 220,
          child: PipelineBay(
            ordinal: '03',
            label: 'Verify and review',
            count: 1,
            children: [
              OrderCard(
                code: 'WO-99',
                project: 'marshal-studio',
                title: 'Long title that wraps across two lines cleanly',
                status: Status.ready,
                doneSteps: 3,
                totalSteps: 3,
                progressLabel: '3/3 PRs',
                summaryLabel: 'Ready to ship',
                summaryStatus: Status.ready,
                onTap: () {},
              ),
            ],
          ),
        ),
      ),
    );

    expect(errors, isEmpty);
  });
}

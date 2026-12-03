import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('unselected and selected OrderCard use plain vs accent border', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 280,
        child: Column(
          children: [
            OrderCard(
              code: 'WO-1',
              project: 'marshal',
              title: 'Unselected order',
              status: Status.idle,
              doneSteps: 1,
              totalSteps: 4,
              progressLabel: '1/4',
              summaryLabel: 'Queued',
              onTap: () {},
            ),
            OrderCard(
              code: 'WO-2',
              project: 'marshal',
              title: 'Selected order',
              status: Status.needsYou,
              doneSteps: 2,
              totalSteps: 4,
              progressLabel: '2/4',
              summaryLabel: 'Decision waiting',
              summaryStatus: Status.needsYou,
              selected: true,
              onTap: () {},
            ),
          ],
        ),
      ),
    );

    final cards = find.byType(OrderCard);
    expect(borderColour(decorationUnder(tester, cards.first)), e.border);
    expect(borderColour(decorationUnder(tester, cards.last)), e.accent);
    expect(styleOf(tester, 'Decision waiting'), e.monoSmall.tint(e.warn));
    expect(find.byType(Segments), findsNWidgets(2));
    expect(find.byType(Dot), findsNWidgets(2));
  });

  testWidgets('tapping OrderCard invokes onTap', (tester) async {
    var taps = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 280,
        child: OrderCard(
          code: 'WO-3',
          project: 'marshal',
          title: 'Clickable order',
          status: Status.ready,
          doneSteps: 4,
          totalSteps: 4,
          progressLabel: '4/4',
          summaryLabel: 'Ready',
          onTap: () => taps++,
        ),
      ),
    );

    await tester.tap(find.text('Clickable order'));
    expect(taps, 1);
  });

  testWidgets('handles 2x text scale without overflow', (tester) async {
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
          child: OrderCard(
            code: 'WO-404',
            project: 'very-long-project-name',
            title: 'A very long work order title that should truncate cleanly',
            status: Status.failed,
            doneSteps: 2,
            totalSteps: 4,
            progressLabel: 'Round 2/3',
            summaryLabel: 'Checks failing on linux',
            summaryStatus: Status.failed,
            onTap: () {},
          ),
        ),
      ),
    );

    expect(errors, isEmpty);
  });

  testWidgets('status maps card tone and shows RunningBar when running', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 280,
        child: Column(
          children: [
            OrderCard(
              code: 'WO-10',
              project: 'marshal',
              title: 'Running order',
              status: Status.running,
              doneSteps: 1,
              totalSteps: 3,
              progressLabel: '1/3',
              summaryLabel: 'Active',
              onTap: () {},
            ),
            OrderCard(
              code: 'WO-11',
              project: 'marshal',
              title: 'Needs attention',
              status: Status.needsYou,
              doneSteps: 1,
              totalSteps: 3,
              progressLabel: '1/3',
              summaryLabel: 'Decision',
              onTap: () {},
            ),
            OrderCard(
              code: 'WO-12',
              project: 'marshal',
              title: 'Failed order',
              status: Status.failed,
              doneSteps: 1,
              totalSteps: 3,
              progressLabel: '1/3',
              summaryLabel: 'Failed',
              onTap: () {},
            ),
          ],
        ),
      ),
    );

    final cards = find.byType(OrderCard);
    expect(borderColour(decorationUnder(tester, cards.at(0))), e.activeBorder);
    expect(borderColour(decorationUnder(tester, cards.at(1))), e.attention);
    expect(borderColour(decorationUnder(tester, cards.at(2))), e.failing);
    expect(find.byType(RunningBar), findsOneWidget);
    expect(
      tester.widget<RunningBar>(find.byType(RunningBar)).tooltip,
      'Running order running',
    );
  });
}

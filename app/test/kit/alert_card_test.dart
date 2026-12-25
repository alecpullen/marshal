import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('a long title and detail are drawn in full at 280 wide and '
      'text scale 2', (tester) async {
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    const title =
        'The factory hit an error seven times in a row while checking the '
        'work item';
    const detail =
        'It keeps trying. The error: tick: item item-1 failed and the next '
        'step waits for a person to read the whole sentence and decide.';
    await pumpKit(
      tester,
      const SizedBox(
        width: 280,
        child: AlertCard(title: title, detail: detail),
      ),
      width: 400,
    );

    expect(tester.takeException(), isNull);
    expect(find.text(title), findsOneWidget);
    expect(find.text(detail), findsOneWidget);
    final titleParagraph = tester.renderObject<RenderParagraph>(
      find.text(title),
    );
    expect(titleParagraph.didExceedMaxLines, isFalse);
    final detailParagraph = tester.renderObject<RenderParagraph>(
      find.text(detail),
    );
    expect(detailParagraph.didExceedMaxLines, isFalse);
    expect(titleParagraph.size.width, lessThanOrEqualTo(280));
    expect(detailParagraph.size.width, lessThanOrEqualTo(280));
  });

  testWidgets('the command is drawn and wraps', (tester) async {
    const command =
        'marshal daemon restart --yield-drain op-1234567890 --and-more-'
        'words-to-make-it-long';
    await pumpKit(
      tester,
      const SizedBox(
        width: 200,
        child: AlertCard(
          title: 'The factory has stopped',
          detail: 'Nothing moves until Marshal restarts.',
          status: Status.failed,
          command: command,
        ),
      ),
      width: 400,
    );

    expect(tester.takeException(), isNull);
    expect(find.text(command), findsOneWidget);
    final paragraph = tester.renderObject<RenderParagraph>(find.text(command));
    expect(paragraph.didExceedMaxLines, isFalse);
  });

  testWidgets('each status has its border', (tester) async {
    Future<SurfaceTone> toneOf(Status status) async {
      await pumpKit(
        tester,
        SizedBox(
          width: 300,
          child: AlertCard(title: 'Something', status: status),
        ),
        width: 400,
      );
      return tester.widget<Surface>(find.byType(Surface)).tone;
    }

    expect(await toneOf(Status.failed), SurfaceTone.failing);
    expect(await toneOf(Status.needsYou), SurfaceTone.attention);
    expect(await toneOf(Status.idle), SurfaceTone.plain);
    expect(await toneOf(Status.ready), SurfaceTone.plain);
    expect(await toneOf(Status.running), SurfaceTone.plain);
  });

  testWidgets('no detail, age, command or action draws nothing for it', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(width: 300, child: AlertCard(title: 'Only a title')),
      width: 400,
    );

    expect(find.text('Only a title'), findsOneWidget);
    expect(find.byType(Text), findsOneWidget);
    expect(find.byType(Btn), findsNothing);
    expect(find.byType(Dot), findsOneWidget);
  });
}

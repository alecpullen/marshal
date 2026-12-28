import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

const _box = SizedBox(width: 200, height: 40, child: Text('held'));

double _opacity(WidgetTester tester, Type of) => tester
    .widget<FadeTransition>(
      find
          .descendant(
            of: find.byType(of),
            matching: find.byType(FadeTransition),
          )
          .first,
    )
    .opacity
    .value;

void main() {
  group('FadeOnChange', () {
    Widget shown(Object? on) => FadeOnChange(on: on, child: _box);

    testWidgets('does not fade what it first draws', (tester) async {
      await pumpKit(tester, shown('a'));
      expect(_opacity(tester, FadeOnChange), 1);
      expect(tester.hasRunningAnimations, isFalse);
    });

    testWidgets('fades in what it changes to', (tester) async {
      await pumpKit(tester, shown('a'));
      await pumpKit(tester, shown('b'));
      expect(_opacity(tester, FadeOnChange), 0);
      await tester.pump();
      await tester.pump(Motion.fast ~/ 2);
      expect(_opacity(tester, FadeOnChange), inExclusiveRange(0, 1));
      await tester.pumpAndSettle();
      expect(_opacity(tester, FadeOnChange), 1);
    });

    testWidgets('does not fade to or from nothing', (tester) async {
      await pumpKit(tester, shown(null));
      await pumpKit(tester, shown('a'));
      expect(_opacity(tester, FadeOnChange), 1);
      await pumpKit(tester, shown(null));
      expect(_opacity(tester, FadeOnChange), 1);
    });

    testWidgets('under reduced motion changes at once', (tester) async {
      await pumpKit(tester, shown('a'), reduceMotion: true);
      await pumpKit(tester, shown('b'), reduceMotion: true);
      expect(_opacity(tester, FadeOnChange), 1);
      expect(tester.hasRunningAnimations, isFalse);
    });
  });

  group('Disclose', () {
    Widget held({required bool open}) => SizedBox(
      width: 200,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [Disclose(open: open, child: _box)],
      ),
    );
    double height(WidgetTester tester) =>
        tester.getSize(find.byType(Disclose)).height;

    testWidgets('drawn open, it does not open', (tester) async {
      await pumpKit(tester, held(open: true));
      expect(height(tester), 40);
      expect(tester.hasRunningAnimations, isFalse);
    });

    testWidgets('closed, it builds nothing', (tester) async {
      await pumpKit(tester, held(open: false));
      expect(find.text('held'), findsNothing);
    });

    testWidgets('opens and closes by size', (tester) async {
      await pumpKit(tester, held(open: false));
      await pumpKit(tester, held(open: true));
      await tester.pump();
      await tester.pump(Motion.base ~/ 2);
      expect(height(tester), inExclusiveRange(0, 40));
      await tester.pumpAndSettle();
      expect(height(tester), 40);

      await pumpKit(tester, held(open: false));
      await tester.pump();
      await tester.pump(Motion.base ~/ 2);
      expect(height(tester), inExclusiveRange(0, 40));
      await tester.pumpAndSettle();
      expect(height(tester), 0);
      expect(find.text('held'), findsNothing);
    });

    testWidgets('under reduced motion opens and closes at once', (
      tester,
    ) async {
      await pumpKit(tester, held(open: false), reduceMotion: true);
      await pumpKit(tester, held(open: true), reduceMotion: true);
      expect(height(tester), 40);
      await pumpKit(tester, held(open: false), reduceMotion: true);
      expect(height(tester), 0);
      expect(tester.hasRunningAnimations, isFalse);
    });
  });

  group('Arrive', () {
    testWidgets('an arriving row has its full height at once', (tester) async {
      await pumpKit(
        tester,
        const SizedBox(width: 200, child: Arrive(child: _box)),
      );
      expect(tester.getSize(find.byType(Arrive)).height, 40);
      await tester.pump(Motion.base ~/ 2);
      expect(tester.getSize(find.byType(Arrive)).height, 40);
      expect(_opacity(tester, Arrive), inExclusiveRange(0, 1));
      await tester.pumpAndSettle();
      expect(_opacity(tester, Arrive), 1);
    });

    testWidgets('under Reduce Motion an arriving row is at rest', (
      tester,
    ) async {
      var done = 0;
      await pumpKit(
        tester,
        SizedBox(
          width: 200,
          child: Arrive(onDone: () => done++, child: _box),
        ),
        reduceMotion: true,
      );
      await tester.pump();
      expect(_opacity(tester, Arrive), 1);
      expect(tester.hasRunningAnimations, isFalse);
      expect(done, 1);
    });
  });

  testWidgets('Appear fades in, and takes a press from the first frame', (
    tester,
  ) async {
    var pressed = 0;
    await pumpKit(tester, Appear(child: Btn('Choose', onTap: () => pressed++)));
    expect(_opacity(tester, Appear), 0);
    await tester.tap(find.text('Choose'));
    expect(pressed, 1);
    await tester.pumpAndSettle();
    expect(_opacity(tester, Appear), 1);
  });

  testWidgets('a sheet fades in and closes at once', (tester) async {
    await pumpKit(
      tester,
      Builder(
        builder: (context) => Btn(
          'Open',
          onTap: () => Sheet.show<void>(
            context,
            const Sheet(title: 'Start work', child: Text('The ask')),
          ),
        ),
      ),
    );
    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.pump(Motion.base ~/ 2);
    expect(tester.hasRunningAnimations, isTrue);
    await tester.pumpAndSettle();
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    expect(find.text('The ask'), findsNothing);
  });

  testWidgets('under reduced motion a sheet is there at once', (tester) async {
    await pumpKit(
      tester,
      Builder(
        builder: (context) => Btn(
          'Open',
          onTap: () => Sheet.show<void>(
            context,
            const Sheet(title: 'Start work', child: Text('The ask')),
          ),
        ),
      ),
      reduceMotion: true,
    );
    await tester.tap(find.text('Open'));
    await tester.pump();
    expect(find.text('The ask'), findsOneWidget);
    expect(tester.hasRunningAnimations, isFalse);
  });
}

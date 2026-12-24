import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  // The outer fade is the pulse; the one inside it fades a changed status in.
  double opacity(WidgetTester tester) => tester
      .widget<FadeTransition>(
        find
            .descendant(
              of: find.byType(Dot),
              matching: find.byType(FadeTransition),
            )
            .first,
      )
      .opacity
      .value;

  testWidgets('Ready is a check and Failed a cross, never a bare dot', (
    tester,
  ) async {
    for (final (status, colour, glyph) in [
      (Status.ready, e.ok, Glyphs.checkmark),
      (Status.failed, e.err, Glyphs.xmark),
    ]) {
      await pumpKit(tester, Dot(status));
      final icons = find.descendant(
        of: find.byType(Dot),
        matching: find.byType(Icon),
      );
      expect(icons, findsOneWidget, reason: '$status draws one mark');
      final icon = tester.widget<Icon>(icons);
      expect(icon.icon, glyph, reason: '$status');
      expect(icon.color, colour, reason: '$status');
      expect(icon.size, Dot.size, reason: '$status');
      expect(
        find.descendant(of: find.byType(Dot), matching: find.byType(Container)),
        findsNothing,
        reason: '$status is a glyph, not a filled dot',
      );
      expect(tester.getSize(find.byType(Dot)), const Size(8, 8));
      expect(hasTip(tester, find.byType(Icon), status.word), isTrue);
    }
  });

  testWidgets('Needs you, Running and Idle stay dots', (tester) async {
    for (final status in [Status.needsYou, Status.running, Status.idle]) {
      await pumpKit(tester, Dot(status));
      expect(
        find.descendant(of: find.byType(Dot), matching: find.byType(Icon)),
        findsNothing,
        reason: '$status is still a dot',
      );
    }
  });

  testWidgets('each status: its colour, its shape, its word', (tester) async {
    for (final (status, colour, hollow) in [
      (Status.needsYou, e.warn, false),
      (Status.running, e.active, false),
      (Status.idle, e.faint, true),
    ]) {
      await pumpKit(tester, Dot(status));
      final d = decorationUnder(tester, find.byType(Dot));
      expect(d.shape, BoxShape.circle);
      if (hollow) {
        expect(d.color, isNull, reason: '$status is hollow');
        expect(borderColour(d), colour);
      } else {
        expect(d.color, colour, reason: '$status');
        expect(d.border, isNull);
      }
      expect(tester.getSize(find.byType(Dot)), const Size(8, 8));
      expect(hasTip(tester, find.byType(Container), status.word), isTrue);
    }
  });

  testWidgets('a fuller tooltip replaces the word', (tester) async {
    await pumpKit(tester, const Dot(Status.running, tooltip: 'Worker running'));
    expect(hasTip(tester, find.byType(Container), 'Worker running'), isTrue);
  });

  testWidgets('running pulses; nothing else moves', (tester) async {
    await pumpKit(tester, const Dot(Status.running));
    final start = opacity(tester);
    await tester.pump(const Duration(milliseconds: 550));
    expect(opacity(tester), lessThan(start));

    await pumpKit(tester, const Dot(Status.ready));
    await tester.pumpAndSettle();
    expect(opacity(tester), 1);
    expect(tester.hasRunningAnimations, isFalse);
  });

  testWidgets('reduced motion stops the pulse', (tester) async {
    await pumpKit(tester, const Dot(Status.running), reduceMotion: true);
    await tester.pump(const Duration(milliseconds: 550));
    expect(opacity(tester), 1);
    expect(tester.hasRunningAnimations, isFalse);
  });

  testWidgets('a dot that stops running stops pulsing', (tester) async {
    await pumpKit(tester, const Dot(Status.running));
    await tester.pump(const Duration(milliseconds: 300));
    await pumpKit(tester, const Dot(Status.ready));
    expect(opacity(tester), 1);
    await tester.pumpAndSettle();
    expect(tester.hasRunningAnimations, isFalse);
  });
}

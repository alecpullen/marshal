import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  Widget list(List<RankedItem> items, {void Function(int, int)? onMove}) =>
      SizedBox(
        width: 600,
        child: RankedList(
          items: items,
          onMove: onMove,
          empty: 'Nothing queued',
        ),
      );

  const items = [
    RankedItem(
      id: 'a',
      rank: 1,
      title: 'Prioritize intake queue labels',
      reason: 'Waiting for a lane',
    ),
    RankedItem(
      id: 'b',
      rank: 2,
      title: 'Factory floor DAG & conduits',
      reason: 'Waiting for Prioritize intake queue labels',
    ),
    RankedItem(id: 'c', rank: 3, title: 'Worker rack TUI handoff'),
  ];

  testWidgets('a row is its rank, its title and its reason', (tester) async {
    await pumpKit(tester, list(items, onMove: (from, to) {}));

    expect(find.byType(Box), findsOneWidget);
    expect(find.byType(Hairline), findsNWidgets(2));
    expect(find.text('1'), findsOneWidget);
    expect(find.text('Prioritize intake queue labels'), findsOneWidget);
    expect(find.text('Waiting for a lane'), findsOneWidget);
    expect(
      styleOf(tester, 'Prioritize intake queue labels').fontWeight,
      e.bodyStrong.fontWeight,
    );
    expect(styleOf(tester, 'Waiting for a lane').color, e.muted);
    // The rank is mono and faint.
    expect(styleOf(tester, '1').color, e.faint);
  });

  testWidgets('an empty list says so in words', (tester) async {
    await pumpKit(tester, list(const [], onMove: (from, to) {}));
    expect(find.text('Nothing queued'), findsOneWidget);
    expect(find.byType(RankedList), findsOneWidget);
  });

  testWidgets('the arrows move a row one place, and stop at the ends', (
    tester,
  ) async {
    final moves = <(int, int)>[];
    await pumpKit(
      tester,
      list(items, onMove: (from, to) => moves.add((from, to))),
    );

    // Six arrows for three rows: the first row's Move up and the last row's
    // Move down are the two without a tap.
    final arrows = find.byType(IconBtn);
    expect(arrows, findsNWidgets(6));
    expect(
      tester.widgetList<IconBtn>(arrows).where((b) => b.onTap != null),
      hasLength(4),
    );

    // Row 3's Move up: the fifth arrow.
    await tester.tap(arrows.at(4));
    expect(moves, [(2, 1)]);

    // Row 1's Move down: the second arrow.
    await tester.tap(arrows.at(1));
    expect(moves, [(2, 1), (0, 1)]);
  });

  testWidgets('a move says why it cannot be done in a tooltip', (tester) async {
    await pumpKit(tester, list(items, onMove: (from, to) {}));
    expect(
      hasTip(tester, find.byIcon(Glyphs.chevron_up).first, 'Move up'),
      isTrue,
    );
    expect(
      hasTip(tester, find.byIcon(Glyphs.chevron_down).first, 'Move down'),
      isTrue,
    );
  });

  testWidgets('dragging a row onto another reports the move', (tester) async {
    final moves = <(int, int)>[];
    await pumpKit(
      tester,
      list(items, onMove: (from, to) => moves.add((from, to))),
    );

    final grip = find.byIcon(Glyphs.line_horizontal_3).first;
    final target = find.text('Worker rack TUI handoff');

    final gesture = await tester.startGesture(tester.getCenter(grip));
    await tester.pump();
    await gesture.moveTo(tester.getCenter(target));
    await tester.pump();
    await gesture.up();
    await tester.pumpAndSettle();

    expect(moves, [(0, 2)]);
  });

  testWidgets('without a move the rows are facts, with no handles or arrows', (
    tester,
  ) async {
    await pumpKit(tester, list(items));
    expect(find.byIcon(Glyphs.line_horizontal_3), findsNothing);
    expect(find.byType(IconBtn), findsNothing);
  });
}

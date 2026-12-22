import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/place_slide.dart';

import '../../support/kit.dart';

/// The page slide between top-level places (Studio redesign R4): which way it
/// goes, that the page it leaves moves out as the new one moves in, that a
/// second switch starts from where the first is, and that a change inside one
/// place moves nothing.
void main() {
  const width = 800.0;

  Widget slide(PlaceKind kind, {String label = ''}) => PlaceSlide(
    placeKey: kind,
    rank: placeRank(kind),
    child: Center(child: Text(label.isEmpty ? kind.name : label)),
  );

  Future<void> pumpSlide(
    WidgetTester tester,
    PlaceKind kind, {
    String label = '',
    bool reduced = false,
  }) => pumpKit(
    tester,
    SizedBox(
      width: width - 32,
      height: 568,
      child: slide(kind, label: label),
    ),
    width: width,
    reduceMotion: reduced,
  );

  double centre(WidgetTester tester, String text) =>
      tester.getCenter(find.text(text)).dx;

  testWidgets('the sidebar order gives the direction, both ways', (
    tester,
  ) async {
    expect(placeRank(PlaceKind.now), lessThan(placeRank(PlaceKind.floor)));
    expect(placeRank(PlaceKind.floor), lessThan(placeRank(PlaceKind.pulls)));
    expect(placeRank(PlaceKind.pulls), lessThan(placeRank(PlaceKind.marshal)));

    await pumpSlide(tester, PlaceKind.now);
    await pumpSlide(tester, PlaceKind.floor);
    await tester.pump(const Duration(milliseconds: 100));
    // Forward: Work comes in from the right, Now leaves to the left.
    expect(centre(tester, 'floor'), greaterThan(centre(tester, 'now')));
    expect(centre(tester, 'now'), lessThan(width / 2));
    expect(centre(tester, 'floor'), greaterThan(width / 2));
    await tester.pumpAndSettle();
    expect(find.text('now'), findsNothing);
    expect(centre(tester, 'floor'), closeTo(width / 2, 0.5));

    await pumpSlide(tester, PlaceKind.now);
    await tester.pump(const Duration(milliseconds: 100));
    // Back: Now comes in from the left, Work leaves to the right.
    expect(centre(tester, 'now'), lessThan(centre(tester, 'floor')));
    expect(centre(tester, 'now'), lessThan(width / 2));
    expect(centre(tester, 'floor'), greaterThan(width / 2));
    await tester.pumpAndSettle();
    expect(find.text('floor'), findsNothing);
  });

  testWidgets('every pair of places slides the right way', (tester) async {
    const kinds = [
      PlaceKind.now,
      PlaceKind.floor,
      PlaceKind.pulls,
      PlaceKind.marshal,
    ];
    for (final from in kinds) {
      for (final to in kinds) {
        if (from == to) continue;
        await pumpSlide(tester, from);
        await tester.pumpAndSettle();
        await pumpSlide(tester, to);
        await tester.pump(const Duration(milliseconds: 80));
        final later = placeRank(to) > placeRank(from);
        expect(
          centre(tester, to.name) > centre(tester, from.name),
          later,
          reason: '${from.name} to ${to.name}',
        );
        await tester.pumpAndSettle();
      }
    }
  });

  testWidgets('a second switch starts from where the first is', (tester) async {
    await pumpSlide(tester, PlaceKind.now);
    await pumpSlide(tester, PlaceKind.floor);
    await tester.pump(const Duration(milliseconds: 100));
    await pumpSlide(tester, PlaceKind.pulls);
    await tester.pump(const Duration(milliseconds: 60));
    // Pull requests is the one coming in; Work, which was coming in, is the one
    // leaving. Nothing of Now is left to overlap them.
    expect(find.text('now'), findsNothing);
    expect(centre(tester, 'pulls'), greaterThan(centre(tester, 'floor')));
    await tester.pumpAndSettle();
    expect(find.text('floor'), findsNothing);
    expect(centre(tester, 'pulls'), closeTo(width / 2, 0.5));
  });

  testWidgets('a change inside a place moves nothing', (tester) async {
    await pumpSlide(tester, PlaceKind.floor, label: 'one');
    await pumpSlide(tester, PlaceKind.floor, label: 'two');
    expect(
      find.descendant(
        of: find.byType(PlaceSlide),
        matching: find.byType(FractionalTranslation),
      ),
      findsNothing,
    );
    expect(find.text('one'), findsNothing);
    expect(centre(tester, 'two'), closeTo(width / 2, 0.5));
  });

  testWidgets('reduced motion changes the page at once', (tester) async {
    await pumpSlide(tester, PlaceKind.now, reduced: true);
    await pumpSlide(tester, PlaceKind.floor, reduced: true);
    expect(find.text('now'), findsNothing);
    expect(centre(tester, 'floor'), closeTo(width / 2, 0.5));
  });

  testWidgets('a place the sidebar does not list changes at once', (
    tester,
  ) async {
    await pumpSlide(tester, PlaceKind.now);
    await pumpSlide(tester, PlaceKind.thread);
    expect(find.text('now'), findsNothing);
    expect(centre(tester, 'thread'), closeTo(width / 2, 0.5));
    await pumpSlide(tester, PlaceKind.floor);
    expect(find.text('thread'), findsNothing);
  });
}

import 'package:flutter/widgets.dart';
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
    expect(placeRank(PlaceKind.floor), lessThan(placeRank(PlaceKind.marshal)));
    expect(placeRank(PlaceKind.marshal), lessThan(placeRank(PlaceKind.pulls)));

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

  testWidgets('a second switch carries on from where the pages are', (
    tester,
  ) async {
    await pumpSlide(tester, PlaceKind.now);
    await pumpSlide(tester, PlaceKind.floor);
    await tester.pump(const Duration(milliseconds: 100));
    final floorBefore = centre(tester, 'floor');
    final nowBefore = centre(tester, 'now');
    await pumpSlide(tester, PlaceKind.pulls);
    // The frame the second switch is built in: nobody has moved yet.
    expect(centre(tester, 'floor'), closeTo(floorBefore, 0.01));
    expect(centre(tester, 'now'), closeTo(nowBefore, 0.01));
    expect(centre(tester, 'pulls'), greaterThan(width));
    await tester.pump(const Duration(milliseconds: 60));
    // Pull requests comes in, and Work, which was coming in, leaves to the left
    // of it.
    expect(centre(tester, 'pulls'), greaterThan(centre(tester, 'floor')));
    expect(centre(tester, 'floor'), lessThan(floorBefore + 0.01));
    await tester.pumpAndSettle();
    expect(find.text('floor'), findsNothing);
    expect(find.text('now'), findsNothing);
    expect(centre(tester, 'pulls'), closeTo(width / 2, 0.5));
  });

  testWidgets('a switch back to the page still leaving turns it round', (
    tester,
  ) async {
    await pumpSlide(tester, PlaceKind.now);
    await pumpSlide(tester, PlaceKind.floor);
    await tester.pump(const Duration(milliseconds: 100));
    final nowBefore = centre(tester, 'now');
    final floorBefore = centre(tester, 'floor');
    await pumpSlide(tester, PlaceKind.now);
    expect(centre(tester, 'now'), closeTo(nowBefore, 0.01));
    expect(centre(tester, 'floor'), closeTo(floorBefore, 0.01));
    await tester.pump(const Duration(milliseconds: 60));
    expect(centre(tester, 'now'), greaterThan(nowBefore));
    expect(centre(tester, 'floor'), greaterThan(floorBefore));
    await tester.pumpAndSettle();
    expect(find.text('floor'), findsNothing);
    expect(centre(tester, 'now'), closeTo(width / 2, 0.5));
  });

  for (final (from, to) in [
    (PlaceKind.now, PlaceKind.floor),
    (PlaceKind.floor, PlaceKind.now),
  ]) {
    testWidgets('a page is built once and keeps its state across a slide, '
        '${from.name} to ${to.name}', (tester) async {
      _Probe.builds.clear();
      Widget probes(PlaceKind kind) => SizedBox(
        width: width - 32,
        height: 568,
        child: PlaceSlide(
          placeKey: kind,
          rank: placeRank(kind),
          child: _Probe(kind.name),
        ),
      );
      await pumpKit(tester, probes(from), width: width);
      await tester.drag(find.byType(ListView), const Offset(0, -300));
      await tester.pump();
      final offset = tester
          .widget<ListView>(find.byType(ListView))
          .controller!
          .offset;
      expect(offset, greaterThan(0));

      await pumpKit(tester, probes(to), width: width);
      await tester.pump(const Duration(milliseconds: 100));
      await tester.pumpAndSettle();
      // The page that left was built once, the one that arrived once, and the
      // one that left kept its scroll offset while it was on its way out.
      expect(_Probe.builds[from.name], 1);
      expect(_Probe.builds[to.name], 1);

      // Back again, and then to the page that is still leaving: it is turned
      // round, not built again; the one that had gone is built anew.
      await pumpKit(tester, probes(from), width: width);
      await tester.pump(const Duration(milliseconds: 100));
      await pumpKit(tester, probes(to), width: width);
      await tester.pumpAndSettle();
      expect(_Probe.builds[to.name], 1);
      expect(_Probe.builds[from.name], 2);
    });
  }

  testWidgets('a leaving page keeps its scroll offset until it is gone', (
    tester,
  ) async {
    _Probe.builds.clear();
    Widget probes(PlaceKind kind) => SizedBox(
      width: width - 32,
      height: 568,
      child: PlaceSlide(
        placeKey: kind,
        rank: placeRank(kind),
        child: _Probe(kind.name),
      ),
    );
    await pumpKit(tester, probes(PlaceKind.now), width: width);
    await tester.drag(find.byType(ListView), const Offset(0, -300));
    await tester.pump();
    final before = tester
        .widget<ListView>(find.byType(ListView))
        .controller!
        .offset;
    await pumpKit(tester, probes(PlaceKind.floor), width: width);
    await tester.pump(const Duration(milliseconds: 100));
    final controller = tester
        .widgetList<ListView>(find.byType(ListView))
        .firstWhere((view) => view.controller!.offset == before)
        .controller!;
    expect(controller.offset, before);
    await tester.pumpAndSettle();
  });

  testWidgets('a change inside a place moves nothing', (tester) async {
    await pumpSlide(tester, PlaceKind.floor, label: 'one');
    await pumpSlide(tester, PlaceKind.floor, label: 'two');
    for (final slot in tester.widgetList<FractionalTranslation>(
      find.descendant(
        of: find.byType(PlaceSlide),
        matching: find.byType(FractionalTranslation),
      ),
    )) {
      expect(slot.translation, Offset.zero);
    }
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

/// A page with state to lose: it counts its builds of State and scrolls.
class _Probe extends StatefulWidget {
  const _Probe(this.name);

  final String name;
  static final builds = <String, int>{};

  @override
  State<_Probe> createState() => _ProbeState();
}

class _ProbeState extends State<_Probe> {
  final controller = ScrollController();

  @override
  void initState() {
    super.initState();
    _Probe.builds[widget.name] = (_Probe.builds[widget.name] ?? 0) + 1;
  }

  @override
  void dispose() {
    controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => ListView(
    controller: controller,
    children: [
      Text(widget.name),
      for (var i = 0; i < 60; i++) Text('${widget.name} row $i'),
    ],
  );
}

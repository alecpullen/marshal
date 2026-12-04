import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/factory/edges_sheet.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

/// The edges sheet (queue spec §5.1, §8): an order's needs and not-alongside
/// choices, the needs locked once the work has started with the reason, and
/// the bridge's own words when it refuses what the person set.
void main() {
  const candidates = [
    EdgeCandidate(id: 'wo-1', title: 'First plan'),
    EdgeCandidate(id: 'wo-2', title: 'Second plan'),
  ];

  EdgesSheet sheet({
    bool started = false,
    List<String> needs = const [],
    List<String> notAlongside = const [],
    Future<String?> Function(Edges edges)? onSave,
    StateKind? state,
  }) => EdgesSheet(
    subject: EdgesSubject(
      id: 'wo-3',
      title: 'Third plan',
      needs: needs,
      notAlongside: notAlongside,
      started: started,
    ),
    candidates: candidates,
    onSave: onSave ?? (edges) async => null,
    state: state,
    stateDetail: state == StateKind.error
        ? 'The edges could not be read.'
        : null,
    staleAge: state == StateKind.stale ? '2m' : null,
    onRetry: () {},
  );

  /// The Needs choices, one per candidate.
  List<Btn> needsChoices(WidgetTester tester) => tester
      .widgetList<Btn>(find.widgetWithText(Btn, 'Needs'))
      .toList(growable: false);

  List<Btn> alongsideChoices(WidgetTester tester) => tester
      .widgetList<Btn>(find.widgetWithText(Btn, 'Not alongside'))
      .toList(growable: false);

  testWidgets('needs are locked once started', (tester) async {
    await pumpKit(tester, sheet(started: true), height: 900);

    final needs = needsChoices(tester);
    expect(needs, isNotEmpty);
    expect(
      needs.every((choice) => choice.onTap == null),
      isTrue,
      reason: 'a started order has made its base from its needs',
    );
    // The reason is a line under the list, not only a tooltip: a person who
    // cannot hover still learns why the choice is closed.
    expect(find.text(EdgesSheet.needsLockedReason), findsOneWidget);

    // Not alongside still changes: a running order may be held beside another.
    expect(
      alongsideChoices(tester).every((choice) => choice.onTap != null),
      isTrue,
    );
  });

  testWidgets('needs can be set before the work starts', (tester) async {
    await pumpKit(tester, sheet(), height: 900);

    expect(
      needsChoices(tester).every((choice) => choice.onTap != null),
      isTrue,
    );
    expect(find.text(EdgesSheet.needsLockedReason), findsNothing);
  });

  testWidgets('a cycle is shown in the bridge\'s words', (tester) async {
    const refusal =
        'set_edges: these edges would make a cycle: wo-1 needs wo-2 and '
        'wo-2 needs wo-1';
    Edges? sent;
    await pumpKit(
      tester,
      sheet(
        onSave: (edges) async {
          sent = edges;
          return refusal;
        },
      ),
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Needs').first);
    await tester.pump();
    await tester.tap(find.text('Save the edges'));
    await tester.pumpAndSettle();

    expect(sent?.needs, ['wo-1']);
    expect(
      find.text(refusal),
      findsOneWidget,
      reason: 'the refusal is the bridge\'s, under the list',
    );
    // The sheet stays open on the choices that caused it.
    expect(find.text('Save the edges'), findsOneWidget);
  });

  testWidgets('a saved choice is marked and sent whole', (tester) async {
    Edges? sent;
    await pumpKit(
      tester,
      sheet(
        needs: const ['wo-2'],
        onSave: (edges) async {
          sent = edges;
          return null;
        },
      ),
      height: 900,
    );

    // The edge the order already holds shows as chosen.
    expect(
      find.descendant(
        of: find.widgetWithText(Btn, 'Needs').last,
        matching: find.byIcon(Glyphs.checkmark),
      ),
      findsOneWidget,
    );

    await tester.tap(find.widgetWithText(Btn, 'Not alongside').first);
    await tester.pump();
    await tester.tap(find.text('Save the edges'));
    await tester.pumpAndSettle();

    expect(sent?.needs, ['wo-2']);
    expect(sent?.notAlongside, ['wo-1']);
  });
}

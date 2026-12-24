import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

/// A list of groups, each a name and its rows' names, one 40 tall each.
Widget _list(
  Map<String, List<String>> groups, {
  Object? scope,
  bool still = false,
  Set<String> folded = const {},
  Map<String, GlobalKey> keys = const {},
}) => SizedBox(
  width: 300,
  child: MotionColumn(
    scope: scope,
    still: still,
    items: [
      for (final MapEntry(key: group, value: rows) in groups.entries)
        MotionGroup(
          group,
          open: !folded.contains(group),
          heading: SizedBox(height: 20, child: Text(group)),
          items: [
            for (final row in rows)
              MotionRow(
                row,
                SizedBox(height: 40, child: Text(row)),
                wrap: keys[row] == null
                    ? null
                    : (child) => KeyedSubtree(key: keys[row], child: child),
              ),
          ],
        ),
    ],
  ),
);

double _height(WidgetTester tester) =>
    tester.getSize(find.byType(MotionColumn)).height;

Future<void> _half(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(Motion.base ~/ 2);
}

void main() {
  testWidgets('a first draw does not move, nor rows filling an empty list', (
    tester,
  ) async {
    await pumpKit(tester, _list({}));
    await pumpKit(
      tester,
      _list({
        'Running': ['one'],
      }),
    );
    expect(_height(tester), 60);
    expect(tester.hasRunningAnimations, isFalse);
  });

  testWidgets('a new row opens', (tester) async {
    await pumpKit(
      tester,
      _list({
        'Running': ['one'],
      }),
    );
    await pumpKit(
      tester,
      _list({
        'Running': ['one', 'two'],
      }),
    );
    await _half(tester);
    expect(_height(tester), inExclusiveRange(60, 100));
    await tester.pumpAndSettle();
    expect(_height(tester), 100);
  });

  testWidgets('a row that has gone closes up, takes no press, and leaves', (
    tester,
  ) async {
    await pumpKit(
      tester,
      _list({
        'Running': ['one', 'two'],
      }),
    );
    await pumpKit(
      tester,
      _list({
        'Running': ['two'],
      }),
    );
    await _half(tester);
    expect(_height(tester), inExclusiveRange(60, 100));
    expect(find.text('one').hitTestable(), findsNothing);
    await tester.pumpAndSettle();
    expect(find.text('one'), findsNothing);
    expect(_height(tester), 60);
  });

  testWidgets('a row changes group, with a GlobalKey of its own', (
    tester,
  ) async {
    final keys = {'one': GlobalKey()};
    await pumpKit(
      tester,
      _list({
        'Running': ['one', 'two'],
        'Needs you': ['three'],
      }, keys: keys),
    );
    await pumpKit(
      tester,
      _list({
        'Running': ['two'],
        'Needs you': ['three', 'one'],
      }, keys: keys),
    );
    expect(tester.takeException(), isNull);
    await _half(tester);
    expect(find.text('one'), findsNWidgets(2));
    await tester.pumpAndSettle();
    expect(find.text('one'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a whole group that goes closes up', (tester) async {
    await pumpKit(
      tester,
      _list({
        'Running': ['one'],
        'Queued': ['two'],
      }),
    );
    await pumpKit(
      tester,
      _list({
        'Running': ['one'],
      }),
    );
    await _half(tester);
    expect(_height(tester), inExclusiveRange(60, 120));
    await tester.pumpAndSettle();
    expect(find.text('Queued'), findsNothing);
    expect(_height(tester), 60);
  });

  testWidgets('another scope, or stale data, redraws at once', (tester) async {
    Future<void> draw(List<String> rows, {Object? scope, bool still = false}) =>
        pumpKit(tester, _list({'Running': rows}, scope: scope, still: still));

    await draw(['one'], scope: 'all');
    await draw(['one', 'two'], scope: 'one project');
    expect(_height(tester), 100);
    await draw(['one'], scope: 'one project', still: true);
    expect(_height(tester), 60);
    // What the next read after stale data brings is a reconnect.
    await draw(['one', 'two'], scope: 'one project');
    expect(_height(tester), 100);
    expect(tester.hasRunningAnimations, isFalse);
  });

  testWidgets('a list replaced at once does not move', (tester) async {
    await pumpKit(
      tester,
      _list({
        'Running': ['a', 'b', 'c'],
      }),
    );
    await pumpKit(
      tester,
      _list({
        'Running': ['d', 'e', 'f'],
      }),
    );
    expect(_height(tester), 140);
    expect(tester.hasRunningAnimations, isFalse);
  });

  testWidgets('folding a group discloses it and moves no row', (tester) async {
    const rows = {
      'Done': ['a', 'b', 'c', 'd', 'e', 'f'],
    };
    await pumpKit(tester, _list(rows, folded: {'Done'}));
    expect(find.text('a'), findsNothing);
    await pumpKit(tester, _list(rows));
    await _half(tester);
    expect(_height(tester), inExclusiveRange(20, 260));
    await tester.pumpAndSettle();
    expect(_height(tester), 260);
  });

  testWidgets('under reduced motion nothing moves', (tester) async {
    Future<void> draw(List<String> rows) =>
        pumpKit(tester, _list({'Running': rows}), reduceMotion: true);

    await draw(['one', 'two']);
    await draw(['two', 'three']);
    expect(find.text('one'), findsNothing);
    expect(_height(tester), 100);
    expect(tester.hasRunningAnimations, isFalse);
  });
}

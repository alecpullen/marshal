import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/bulk_hold.dart';

/// Holding or releasing several items at once (W4): each item answers for
/// itself and a failure does not stop the rest.
void main() {
  test('holds each in order and goes on past a failure', () async {
    final called = <String>[];
    final results = await holdEach(
      [
        (host: 'alpha', itemID: 'wo-1'),
        (host: 'alpha', itemID: 'wo-2'),
        (host: 'beta', itemID: 'wo-3'),
      ],
      (host, itemID) async {
        called.add('$host/$itemID');
        if (itemID == 'wo-2') throw StateError('already held');
      },
    );

    expect(called, ['alpha/wo-1', 'alpha/wo-2', 'beta/wo-3']);
    expect(
      [for (final result in results) (result.host, result.itemID)],
      [('alpha', 'wo-1'), ('alpha', 'wo-2'), ('beta', 'wo-3')],
    );
    expect(results[0].failure, isNull);
    expect(results[1].failure, contains('already held'));
    expect(results[2].failure, isNull);
  });

  test('an empty list answers nothing', () async {
    final results = await holdEach(const [], (_, _) async {});
    expect(results, isEmpty);
  });
}

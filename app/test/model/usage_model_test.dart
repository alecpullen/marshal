import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/usage_model.dart';

import '../support/inference.dart';

void main() {
  final now = DateTime(2026, 12, 14, 12);

  test('days, totals and shares', () {
    final model = usageFixture(now);
    addTearDown(model.dispose);
    expect(spokenTokens(model.totalTokens), '8.4 billion');
    expect(model.paidUSD, 97.98);
    expect(model.days.length, 7);
    expect(model.days.last.label, 'Today');
    expect(model.days.first.label, 'Tue');
    expect(model.shares.first.name, 'deepseek-v4.1-flash');
    expect(model.shares.first.fraction, 1);
    expect(shortTokens(model.shares.first.tokens), '5.50 bn');
  });

  test('days are the bridge\'s UTC days, the newest seven', () {
    // Half a day ahead of UTC: it is already the 15th here.
    final model = usageFixture(_Ahead(DateTime.utc(2026, 12, 14, 20)));
    addTearDown(model.dispose);
    expect(model.days.length, 7);
    expect(model.days.last.label, 'Today');
    expect(model.days.last.date, '2026-12-14');
  });
}

/// A clock in a zone ahead of UTC.
class _Ahead implements DateTime {
  _Ahead(this.utc);

  final DateTime utc;

  DateTime get _local => utc.add(const Duration(hours: 12));

  @override
  DateTime toUtc() => utc;
  @override
  int get year => _local.year;
  @override
  int get month => _local.month;
  @override
  int get day => _local.day;

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

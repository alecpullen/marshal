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
}

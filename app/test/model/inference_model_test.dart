import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/inference_model.dart';

import '../support/inference.dart';

void main() {
  final now = DateTime(2026, 12, 14, 12);

  InferenceProvider of(InferenceModel model, String id) =>
      model.providers.firstWhere((p) => p.id == id);

  test('a provider nothing is routed to is not in use and never named', () {
    final model = inferenceFixture(now, plans: inferencePlans(now, week: .2));
    addTearDown(model.dispose);
    expect(of(model, 'opencode-go').inUse, isFalse);
    expect(of(model, 'opencode-go').unusedFact, '82% of the month');
    expect(model.warning, isNull);
  });

  test('the bar names a provider past 75% of a window', () {
    final model = inferenceFixture(now);
    addTearDown(model.dispose);
    expect(model.warning!.text, 'Ollama Cloud 82%');
    expect(model.warning!.fault, isFalse);
  });

  test('a provider at its limit is named first, with when it is back', () {
    final model = inferenceFixture(
      now,
      plans: inferencePlans(now, limited: true),
    );
    addTearDown(model.dispose);
    expect(model.warning!.text, 'Claude agent back at 14:00');
    expect(model.warning!.fault, isTrue);
  });

  test('a provider says its turns, lanes and resets', () {
    final model = inferenceFixture(now);
    addTearDown(model.dispose);
    expect(of(model, 'ollama-cloud').tag, '1 working');
    expect(
      of(model, 'ollama-cloud').notes(now).single,
      '5 hours resets at 15:00, the week on Thursday',
    );
    final unmetered = of(model, 'openscale.so');
    expect((unmetered.lanes, unmetered.working), (2, 2));
    expect(unmetered.notes(now), ['No usage limit']);
    expect(of(model, 'local').name, 'On this machine');
  });

  test('a paused provider is one line, with where its work goes', () {
    final model = inferenceFixture(now, paused: true);
    addTearDown(model.dispose);
    expect(model.pausedLines('local'), [
      'Ollama Cloud is paused until 14:00. Its work is going to Openscale.',
    ]);
  });

  test('a balance of nothing is not said', () {
    const provider = InferenceProvider(
      host: 'local',
      id: 'p',
      name: 'P',
      inUse: true,
      balances: [UsageBalance(label: 'purchased', remaining: 0)],
    );
    expect(provider.notes(now), isEmpty);
  });

  test('pools and slots say what is routed', () {
    expect(inferenceRouting().routed, {
      'ollama-cloud',
      'openscale.so',
      'local',
    });
    expect(const InferenceRouting().routed, isNull);
  });
}

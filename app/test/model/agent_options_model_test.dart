import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/agent_options_model.dart';

AgentOption _model({String current = 'sonnet'}) => AgentOption(
  id: 'model',
  category: 'model',
  name: 'Model',
  current: current,
  values: const [
    AgentOptionValue(
      value: 'sonnet',
      name: 'Sonnet 5',
      description: 'Balanced',
    ),
    AgentOptionValue(
      value: 'opus',
      name: 'Opus 5.6',
      description: 'Most capable',
    ),
  ],
);

AgentOption _effort({String current = 'high'}) => AgentOption(
  id: 'effort',
  category: 'thought_level',
  name: 'Effort',
  current: current,
  values: const [
    AgentOptionValue(value: 'low', name: 'Low'),
    AgentOptionValue(value: 'high', name: 'High', description: 'Thinks more'),
  ],
);

AgentOptions _options() => AgentOptions(options: [_model(), _effort()]);

void main() {
  test('reads the options the agent offers', () async {
    final model = AgentOptionsModel(
      read: () async => _options(),
      set: (_, _) async => _options(),
    );
    await model.refresh();
    expect(model.options, hasLength(2));
    expect(model.options.first.isModel, isTrue);
    expect(model.options.first.name, 'Model');
    expect(model.options.first.currentName, 'Sonnet 5');
    expect(model.options.first.values.first.description, 'Balanced');
    expect(model.options.last.isModel, isFalse);
    expect(model.options.last.currentName, 'High');
    expect(model.failure, isNull);
    expect(model.changing, isNull);
  });

  test('the chip label falls back to the option name', () async {
    final withValue = AgentOptionView.fromWire(_model());
    expect(withValue.chipLabel, 'Sonnet 5');

    final withoutValue = AgentOptionView.fromWire(_model(current: ''));
    expect(withoutValue.currentName, isNull);
    expect(withoutValue.chipLabel, 'Model');

    final unlisted = AgentOptionView.fromWire(_model(current: 'haiku'));
    expect(unlisted.currentName, isNull);
    expect(unlisted.chipLabel, 'Model');
  });

  test('a change shows at once and is confirmed by the answer', () async {
    final answered = Completer<AgentOptions>();
    final model = AgentOptionsModel(
      read: () async => _options(),
      set: (id, value) {
        expect(id, 'model');
        expect(value, 'opus');
        return answered.future;
      },
    );
    await model.refresh();
    final change = model.choose('model', 'opus');
    await Future<void>.delayed(Duration.zero);
    expect(model.options.first.currentName, 'Opus 5.6');
    expect(model.changing, 'model');
    answered.complete(
      AgentOptions(
        options: [
          _model(current: 'opus'),
          _effort(),
        ],
      ),
    );
    await change;
    expect(model.options.first.currentName, 'Opus 5.6');
    expect(model.changing, isNull);
    expect(model.failure, isNull);
  });

  test('a refused change is restored with the daemon\'s words', () async {
    final model = AgentOptionsModel(
      read: () async => _options(),
      set: (_, _) async =>
          throw BridgeFailure(409, '{"error":"the agent no longer offers it"}'),
    );
    await model.refresh();
    await model.choose('model', 'opus');
    expect(model.options.first.currentName, 'Sonnet 5');
    expect(model.changing, isNull);
    expect(model.failure, 'the agent no longer offers it');
  });

  test(
    'an unsupported daemon leaves the options empty with no failure',
    () async {
      final model = AgentOptionsModel(
        read: () async => throw BridgeFailure(404, 'page not found'),
        set: (_, _) async => _options(),
      );
      await model.refresh();
      expect(model.options, isEmpty);
      expect(model.failure, isNull);
      expect(model.changing, isNull);
    },
  );

  test('a late answer is dropped', () async {
    final first = Completer<AgentOptions>();
    final second = Completer<AgentOptions>();
    var reads = 0;
    final model = AgentOptionsModel(
      read: () => (++reads == 1 ? first : second).future,
      set: (_, _) async => _options(),
    );
    final slow = model.refresh();
    final fast = model.refresh();
    second.complete(AgentOptions(options: [_model(current: 'opus')]));
    await fast;
    expect(model.options, hasLength(1));
    expect(model.options.first.currentName, 'Opus 5.6');
    first.complete(_options());
    await slow;
    expect(model.options, hasLength(1));
    expect(model.options.first.currentName, 'Opus 5.6');
  });

  test('an answer after dispose is dropped', () async {
    final pending = Completer<AgentOptions>();
    final model = AgentOptionsModel(
      read: () => pending.future,
      set: (_, _) async => _options(),
    );
    final read = model.refresh();
    model.dispose();
    pending.complete(_options());
    await read;
    expect(model.options, isEmpty);
  });
}

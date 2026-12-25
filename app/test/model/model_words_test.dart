import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/model_words.dart';

import '../support/inference.dart';

void main() {
  group('modelDisplayName', () {
    const cases = {
      'deepseek/deepseek-v4.1-flash': 'DeepSeek V4.1 Flash',
      'deepseek-v4.1-flash:1214': 'DeepSeek V4.1 Flash',
      'openscale.so/deepseek/deepseek-v4.1-flash': 'DeepSeek V4.1 Flash',
      'haiku': 'Haiku',
      'agent:claude/haiku': 'Haiku',
      'minimax/minimax-m2': 'MiniMax M2',
      'glm/glm-5': 'GLM 5',
      'qwen3-coder': 'Qwen3 Coder',
    };
    cases.forEach((id, words) {
      test('"$id" is "$words"', () {
        expect(modelDisplayName(id), words);
      });
    });

    test('an id it cannot improve is answered as it is', () {
      expect(modelDisplayName(''), '');
      expect(modelDisplayName('provider/'), 'provider/');
    });
  });

  group('priorityOrderWords', () {
    test('no routing read yet keeps the plain menu', () {
      expect(priorityOrderWords(null, 'build'), isNull);
    });

    test('an item with no pool keeps the plain menu', () {
      expect(priorityOrderWords(inferenceRouting(), ''), isNull);
    });

    test('an item on a pool gets its order words per tier', () {
      final routing = inferenceRouting();
      final words = priorityOrderWords(routing, 'build');
      expect(words, isNotNull);
      expect(words!('high'), orderWords(routing, 'build', 'high'));
    });
  });

  group('orderWords', () {
    final routing = inferenceRouting();
    test('a priority names its providers in order', () {
      expect(
        orderWords(routing, 'factory', 'normal'),
        'Openscale, then On this machine, then Ollama Cloud',
      );
    });

    test('urgent reads high', () {
      expect(
        orderWords(routing, 'factory', 'urgent'),
        orderWords(routing, 'factory', 'high'),
      );
    });

    test('an unknown pool has no words', () {
      expect(orderWords(routing, 'nope', 'high'), '');
    });
  });
}

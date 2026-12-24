import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/provider_words.dart';

void main() {
  test('an external agent provider reads as its agent', () {
    expect(providerDisplayName('agent:claude'), 'Claude agent');
    expect(providerDisplayName('agent:claude-code'), 'Claude Code agent');
  });

  test('other provider names are unchanged', () {
    expect(providerDisplayName('ollama-cloud'), 'Ollama Cloud');
    expect(providerDisplayName('openscale.so'), 'Openscale');
  });
}

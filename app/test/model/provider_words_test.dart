import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/provider_words.dart';

void main() {
  test('an external agent provider reads as its agent', () {
    expect(providerDisplayName('agent:claude'), 'Claude agent');
    expect(providerDisplayName('agent:claude-code'), 'Claude Code agent');
    expect(providerDisplayName('agent:claude/opus'), 'Claude agent (opus)');
  });

  test("an account's usage is named", () {
    expect(providerDisplayName('agent:claude@sam'), 'Claude agent (sam)');
    expect(
      providerDisplayName('agent:claude@sam/opus'),
      'Claude agent (sam, opus)',
    );
  });

  test('an agent name edge case keeps its shape', () {
    expect(providerDisplayName('agent:claude/'), 'Claude agent');
    expect(
      providerDisplayName('agent:claude/anthropic/opus'),
      'Claude agent (anthropic/opus)',
    );
    expect(providerDisplayName('agent:'), 'agent:');
    expect(providerDisplayName('agent:@sam'), 'agent:@sam');
  });

  test('other provider names are unchanged', () {
    expect(providerDisplayName('ollama-cloud'), 'Ollama Cloud');
    expect(providerDisplayName('openscale.so'), 'Openscale');
  });

  test('the ChatGPT subscription is called ChatGPT', () {
    expect(providerDisplayName('openai-codex'), 'ChatGPT');
  });

  test('a provider named by a person keeps its name', () {
    expect(providerDisplayName('codex-sub'), 'Codex Sub');
    expect(providerDisplayName('agent:openai-codex'), 'Openai Codex agent');
  });
}

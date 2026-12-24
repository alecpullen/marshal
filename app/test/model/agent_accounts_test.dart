import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/agent_accounts.dart';

const _agents = <String, ExternalAgent>{
  'claude': ExternalAgent(
    command: 'claude-agent-acp',
    title: 'Claude Agent',
    plans: true,
    person: 'owner@example.com',
  ),
  'claude@sam': ExternalAgent(
    command: 'claude-agent-acp',
    title: 'Claude Agent (Sam)',
    plans: true,
    accountOf: 'claude',
    person: 'sam@example.com',
  ),
  'claude@bob': ExternalAgent(
    command: 'claude-agent-acp',
    title: 'Claude Agent (Bob)',
    plans: true,
    accountOf: 'claude',
    person: 'bob@example.com',
  ),
};

void main() {
  test('the account that belongs to you is preferred', () {
    expect(
      preferredAccount(_agents, 'claude', 'SAM@example.com'),
      'claude@sam',
    );
    expect(
      preferredAccount(_agents, 'claude', 'bob@example.com'),
      'claude@bob',
    );
  });

  test("without a name the agent's own is used", () {
    expect(preferredAccount(_agents, 'claude', null), 'claude');
    expect(preferredAccount(_agents, 'claude', ''), 'claude');
    expect(preferredAccount(_agents, 'claude', 'nobody@example.com'), 'claude');
    expect(preferredAccount(_agents, 'codex', 'sam@example.com'), 'codex');
  });

  test('an account name is answered as it is', () {
    expect(
      preferredAccount(_agents, 'claude@bob', 'sam@example.com'),
      'claude@bob',
    );
  });

  test('an account with a problem is not suggested', () {
    final broken = <String, ExternalAgent>{
      ..._agents,
      'claude@sam': const ExternalAgent(
        command: 'claude-agent-acp',
        title: 'Claude Agent (Sam)',
        plans: true,
        accountOf: 'claude',
        person: 'sam@example.com',
        problem: 'its folder is gone',
      ),
    };
    expect(preferredAccount(broken, 'claude', 'sam@example.com'), 'claude@sam');
    expect(
      preferredRunnableAccount(broken, 'claude', 'sam@example.com'),
      'claude',
    );
    expect(
      preferredRunnableAccount(_agents, 'claude', 'sam@example.com'),
      'claude@sam',
    );
  });

  test('only a trusted, named caller suggests an account', () {
    const trusted = CallerIdentity(
      actor: Actor(kind: 'user', name: 'sam@example.com'),
      configured: true,
      trusted: true,
    );
    expect(callerPerson(trusted), 'sam@example.com');
    expect(
      callerPerson(
        const CallerIdentity(
          actor: Actor(kind: 'user', name: 'sam@example.com'),
          configured: true,
          trusted: false,
        ),
      ),
      isNull,
    );
    expect(
      callerPerson(
        const CallerIdentity(
          actor: Actor(kind: 'owner'),
          configured: false,
          trusted: true,
        ),
      ),
      isNull,
    );
    expect(callerPerson(null), isNull);
  });
}

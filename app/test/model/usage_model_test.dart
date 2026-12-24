import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/model/usage_model.dart';

/// A plan reading on [host] for [providers], as the section holds it.
HostPlanUsage _hostReading(
  String host,
  List<ProviderUsage> providers, {
  String? error,
}) => HostPlanUsage(
  host: host,
  answer: ProviderUsageAnswer(providers: providers),
  error: error,
);

void main() {
  final now = DateTime.utc(2026, 12, 20, 10, 5);

  test('a plan reading becomes one row per provider with the fullest '
      'window as its value', () {
    final hosts = [
      _hostReading('local', [
        ProviderUsage(
          provider: 'opencode-go',
          plan: 'Pro',
          observedAt: now
              .subtract(const Duration(minutes: 4))
              .toIso8601String(),
          windows: [
            UsageWindow(label: '5 hours', used: .61),
            UsageWindow(label: 'week', used: .94),
          ],
        ),
        ProviderUsage(
          provider: 'chatgpt',
          plan: 'plus',
          observedAt: now
              .subtract(const Duration(minutes: 2))
              .toIso8601String(),
          windows: [UsageWindow(label: 'week', used: .5)],
        ),
      ]),
    ];

    final rows = planUsageRows(hosts, now);

    expect(rows, hasLength(2));
    expect(rows.every((row) => row.kind == UsageRowKind.plan), isTrue);

    final opencode = rows[0];
    expect(opencode.id, 'local/opencode-go');
    expect(opencode.name, 'Opencode Go');
    expect(opencode.description, 'local');
    expect(opencode.value, '94%');
    expect(opencode.facts, contains(('Plan', 'Pro')));
    expect(opencode.facts, contains(('Window', 'week')));
    expect(opencode.facts, contains(('Age', '4m ago')));

    final chatgpt = rows[1];
    expect(chatgpt.id, 'local/chatgpt');
    expect(chatgpt.value, '50%');
    expect(chatgpt.facts, contains(('Window', 'week')));
  });

  test('an agent reading is titled Claude agent and keeps its raw id', () {
    final hosts = [
      _hostReading('local', [
        ProviderUsage(
          provider: 'agent:claude',
          plan: 'pro',
          windows: [UsageWindow(label: '5 hours', used: .48)],
        ),
      ]),
    ];

    final rows = planUsageRows(hosts, now);

    expect(rows, hasLength(1));
    expect(rows.single.id, 'local/agent:claude');
    expect(rows.single.name, 'Claude agent');
    expect(rows.single.value, '48%');
  });

  test('a provider whose poll failed keeps its row with the error sentence '
      'in the detail', () {
    final hosts = [
      _hostReading('local', [
        ProviderUsage(
          provider: 'opencode-go',
          error: 'the balance endpoint answered 403',
        ),
      ], error: 'the host did not answer'),
    ];

    final rows = planUsageRows(hosts, now);

    expect(rows, hasLength(1));
    expect(rows.single.id, 'local/opencode-go');
    expect(rows.single.value, '');
    expect(
      rows.single.facts,
      contains((
        'Error',
        'the balance endpoint answered 403 · the host did not answer',
      )),
    );
  });
}

import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/agent_accounts.dart';
import 'package:marshal_app/src/model/agent_accounts_model.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/order_model.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';

import '../support/account_fixtures.dart';
import '../support/inference.dart';

/// Answers `'<method> <path>'` with a canned reply and records each request.
class _Scripted implements Transport {
  _Scripted(this.replies);

  final Map<String, Response> replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return replies['${request.method} ${request.path}'] ??
        const Response(status: 404, body: '{"error":"no canned route"}');
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();

  Request the(String method, String path) =>
      requests.singleWhere((r) => r.method == method && r.path == path);
}

Response _ok(Object body) => Response(status: 200, body: jsonEncode(body));

ExternalAgents _agents({bool limited = false}) => ExternalAgents(
  agents: accountAgents(limited: limited),
  detected: const [],
  projects: const [],
  keyStore: 'keychain',
  allowed: true,
);

const _sam = CallerIdentity(
  actor: Actor(kind: 'person', name: 'sam@example.com'),
  configured: true,
  trusted: true,
);

const _untrusted = CallerIdentity(
  actor: Actor(kind: 'unidentified'),
  configured: false,
  trusted: false,
  reason: 'no identity header is configured',
);

void main() {
  group('whose account a conversation is on', () {
    test('nobody is locked while no limit is on', () {
      expect(
        sendingLimitedTo(accountAgents(), 'claude@sam', accountCaller),
        isNull,
      );
    });

    test('a limit locks everyone but the owner, by name or by title', () {
      final agents = accountAgents(limited: true);
      for (final said in ['claude@sam', 'Claude Agent (Sam)']) {
        expect(sendingLimitedTo(agents, said, accountCaller), 'Sam');
        expect(sendingLimitedTo(agents, said, _sam), isNull);
      }
    });

    test('a locked composer sends nothing and keeps the draft', () async {
      var sent = 0;
      final view = ThreadViewState()..draft = 'Sort the columns';
      final model = ComposerModel(
        prompt: (_) async => sent++,
        steer: (_) async => sent++,
        cancel: () async {},
        setMode: (_) async {},
        access: () async => const AccessState(
          mode: 'act',
          auto: false,
          system: false,
          revision: 1,
        ),
        view: view,
        limitedTo: () async => 'Sam',
      );
      await Future<void>.delayed(Duration.zero);
      await model.send(view.draft);
      expect(model.limitedTo, 'Sam');
      expect(sent, 0);
      expect(view.draft, 'Sort the columns');
    });

    test('a send refused with account_owner keeps what was typed', () async {
      final transport = _Scripted({
        'POST /api/sessions/a-1/prompt': const Response(
          status: 403,
          body:
              '{"error":"Only sam@example.com can send messages on Claude '
              'Agent (Sam).","code":"account_owner"}',
        ),
      });
      final view = ThreadViewState()..draft = 'Sort the columns';
      final model = ComposerModel.forSession(
        BridgeClient(transport),
        'a-1',
        view: view,
      );
      await model.send(view.draft);
      expect(view.draft, 'Sort the columns');
      expect(model.failure, contains('Only sam@example.com can send'));
    });
  });

  group('the accounts model', () {
    _Scripted bridge({CallerIdentity identity = accountCaller}) => _Scripted({
      'GET /api/external-agents': _ok(_agents().toJson()),
      'GET /api/identity': _ok(identity.toJson()),
      'PUT /api/external-agents/claude/accounts/sam': _ok(_agents().toJson()),
      'DELETE /api/external-agents/claude/accounts/sam': _ok(
        _agents().toJson(),
      ),
      'PUT /api/external-agents/claude/owner': _ok(_agents().toJson()),
      'POST /api/external-agents/probe': _ok(
        const AgentProbe(
          loadSession: false,
          modes: [],
          needsSignIn: true,
        ).toJson(),
      ),
    });

    Map<String, dynamic> bodyOf(Request request) =>
        jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>;

    test('reading turns no limit on and writes nothing', () async {
      final transport = bridge();
      final model = AgentAccountsModel(BridgeClient(transport))..open('claude');
      await model.load();
      expect(transport.requests.where((r) => r.method == 'PUT'), isEmpty);
      expect(model.accounts.map((a) => a.ownerOnly), [false, false]);
      expect(model.accounts.last.signIn, SignInState.signedOut);
    });

    test('the machine sign-in takes its limit by the owner route', () async {
      final transport = bridge();
      final model = AgentAccountsModel(BridgeClient(transport))..open('claude');
      await model.load();
      await model.setOwnerOnly('claude', true);
      expect(
        bodyOf(transport.the('PUT', '/api/external-agents/claude/owner')),
        {'ownerOnly': true},
      );
      expect(model.loginCommand('claude'), 'marshal agents login claude');
      expect(
        model.loginCommand('claude@sam'),
        'marshal agents login claude sam',
      );
    });

    test('taking the owner away lifts the limit with it', () async {
      final transport = bridge();
      final model = AgentAccountsModel(BridgeClient(transport))..open('claude');
      await model.load();
      await model.setPerson('claude@sam', '');
      expect(
        bodyOf(
          transport.the('PUT', '/api/external-agents/claude/accounts/sam'),
        ),
        {'person': '', 'ownerOnly': false},
      );
    });

    test('says why when nobody can be told apart', () async {
      final model = AgentAccountsModel(
        BridgeClient(bridge(identity: _untrusted)),
      )..open('claude');
      await model.load();
      expect(model.limitBlocked, contains('no identity header is configured'));
    });
  });

  group('who a provider works for', () {
    test('saving keeps every other field of the budgets', () async {
      final state = FactoryHostSettingsState(
        settings: inferenceSettings,
        slotLimit: 8,
        effective: 2,
        laneCeiling: 8,
        eTag: '"one"',
      );
      final kept = FactoryHostSettings.fromJson({
        ...inferenceSettings.toJson(),
        'providerBudgets': {
          for (final MapEntry(:key, :value)
              in inferenceSettings.providerBudgets!.entries)
            key: {
              ...value.toJson(),
              if (key == 'openscale.so') 'people': ['sam@example.com'],
            },
        },
      });
      final transport = _Scripted({
        'GET /api/factory/host-settings': _ok(state.toJson()),
        'GET /api/models': _ok(inferenceModels.toJson()),
        'PUT /api/factory/host-settings': _ok(
          FactoryHostSettingsState(
            settings: kept,
            slotLimit: 8,
            effective: 2,
            laneCeiling: 8,
            eTag: '"two"',
          ).toJson(),
        ),
      });
      final model = OrderModel(
        client: BridgeClient(transport),
        host: 'local',
        projects: () => const [],
      );
      await model.load();
      await model.setPeople('openscale.so', ['sam@example.com']);
      final put = transport.the('PUT', '/api/factory/host-settings');
      final sent = jsonDecode(jsonEncode(put.body)) as Map<String, dynamic>;
      expect(sent, jsonDecode(jsonEncode(kept.toJson())));
      expect(put.headers['If-Match'], '"one"');
      expect(model.peopleFor('openscale.so'), ['sam@example.com']);
      expect(model.refusal, isNull);
    });
  });

  group('whose account approved work uses', () {
    test('the choice is saved beside every other setting', () async {
      ProjectSettings? written;
      final model = ProjectModel(
        root: '/home/u/alpha',
        name: 'alpha',
        read: () async => ProjectSettingsVersion(
          settings: ProjectSettings.fromJson({
            'routing': {'profile': 'balanced'},
            'mode': 'act',
            'intake': {
              'repoId': 'repo-1',
              'labels': ['studio'],
            },
          }),
          etag: 'v1',
        ),
        write: (next, etag) async {
          written = next;
          return ProjectSettingsVersion(settings: next, etag: 'v2');
        },
      );
      await model.load();
      model.setAgentAccount('approver');
      await model.save();
      expect(written?.agentAccount, 'approver');
      expect(written?.mode, 'act');
      expect(written?.intake.repoID, 'repo-1');
    });
  });
}

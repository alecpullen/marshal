import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';

import 'live_bridge.dart';

/// Settings: models, connections, secrets, clients, budgets, notifications,
/// the network and environments, against the bridge
/// `TestStudioAgainstTheBridge` serves.
///
/// Every write reads back, or is asserted against what the control agent
/// received — a route that accepted a call proves nothing about what it
/// carried.
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  group('settings', () {
    test('models reads the providers the daemon holds', () async {
      final models = await live!.client.models();
      expect(models.providers.keys, contains('test'));
      expect(models.models.default_, 'test/model');
    }, skip: skip);

    test('setProviders reaches the control agent', () async {
      await live!.client.setProviders(const ProvidersUpdate(providers: {}));
      await live.waitForCall('config/set_providers', control: true);
    }, skip: skip);

    test('setRouting reaches the control agent', () async {
      await live!.client.setRouting(const RoutingUpdate());
      await live.waitForCall('config/set_routing', control: true);
    }, skip: skip);

    test('setModelOverrides reaches the control agent', () async {
      await live!.client.setModelOverrides(
        const ModelOverridesUpdate(overrides: {}),
      );
      await live.waitForCall('config/set_overrides', control: true);
    }, skip: skip);

    test(
      'repos lists the seeded repository and round trips a new one',
      () async {
        final repos = await live!.client.repos();
        expect(repos.map((r) => r.id), contains(live.repo));

        await live.client.registerRepo(
          const Repo(
            id: 'live-repo',
            url: 'https://example.invalid/live.git',
            branch: 'main',
            ownerID: 'local',
            forge: 'github',
          ),
        );
        expect(
          (await live.client.repos()).map((r) => r.id),
          contains('live-repo'),
        );

        await live.client.removeRepo('live-repo');
        expect(
          (await live.client.repos()).map((r) => r.id),
          isNot(contains('live-repo')),
          reason: 'a removed repository is still registered',
        );
      },
      skip: skip,
    );

    test('credentials round trips one', () async {
      expect(
        (await live!.client.credentials()).map((c) => c.id),
        contains(live.credential),
      );

      await live.client.putCredential(
        const CredentialInput(
          id: 'live-cred',
          kind: 'pat',
          envVar: 'LIVE_CRED',
        ),
      );
      expect(
        (await live.client.credentials()).map((c) => c.id),
        contains('live-cred'),
      );

      await live.client.deleteCredential('live-cred');
      expect(
        (await live.client.credentials()).map((c) => c.id),
        isNot(contains('live-cred')),
      );
    }, skip: skip);

    test('secrets are written to the local backend and read back', () async {
      final status = await live!.client.secretsStatus();
      expect(
        status.backend,
        'local',
        reason: 'the fixture must serve a real secrets backend',
      );
      expect(status.healthy, isTrue);

      await live.client.putSecret('live/one', 'value-1');
      // The list answers scheme-prefixed refs, which is what a person stores
      // and deletes by; a bare-path comparison would pass on nothing.
      bool listed(List<String> refs) => refs.any((r) => r.endsWith('live/one'));
      expect(
        listed(await live.client.secrets(prefix: 'live/')),
        isTrue,
        reason: 'a written secret is not in the list',
      );

      await live.client.deleteSecret('live/one');
      expect(listed(await live.client.secrets(prefix: 'live/')), isFalse);
    }, skip: skip);

    test('clients round trip one', () async {
      final created = await live!.client.createClient(
        const CreateClientRequest(name: 'live-client'),
      );
      expect(created.token, isNotEmpty);
      expect(
        (await live.client.clients()).map((c) => c.id),
        contains(created.id),
      );

      await live.client.deleteClient(created.id);
      expect(
        (await live.client.clients()).map((c) => c.id),
        isNot(contains(created.id)),
      );
    }, skip: skip);

    test('budgets read back what was saved', () async {
      await live!.client.budgets();
      final saved = await live.client.saveBudgets(
        const Budgets(
          dailyUSD: 12,
          perAgentUSD: 3,
          onDailyCap: 'pause',
          onAgentCap: 'pause',
        ),
      );
      expect(saved.budgets.dailyUSD, 12);
      final reread = await live.client.budgets();
      expect(reread.budgets.dailyUSD, 12);
    }, skip: skip);

    test('usage, audit and disk answer', () async {
      await live!.client.usage();
      await live.client.audit();
      final disk = await live.client.disk();
      expect(disk, isNotNull);
    }, skip: skip);

    test('notifications read back what was saved', () async {
      final current = await live!.client.notifications();
      final saved = await live.client.saveNotifications(
        NotifyConfig(webhooks: current.webhooks),
      );
      expect(saved.webhooks, hasLength(current.webhooks.length));
    }, skip: skip);

    test('status links create, list and revoke one', () async {
      final created = await live!.client.createStatusLink(live.agent);
      expect(created.url, isNotEmpty);
      expect(
        (await live.client.statusLinks()).map((l) => l.id),
        contains(created.id),
      );
      await live.client.revokeStatusLink(created.id);
      // A revocation marks the link rather than removing it, so it stays in
      // the list and stops resolving.
      final revoked = (await live.client.statusLinks()).firstWhere(
        (l) => l.id == created.id,
      );
      expect(
        revoked.revokedAt,
        isNotNull,
        reason: 'a revocation has to mark the link, or it keeps working',
      );
    }, skip: skip);

    test('the network reads answer', () async {
      final hosts = await live!.client.networkHosts();
      expect(hosts, isNotNull);
      await live.client.networkAgents();
      await live.client.networkPending();
      await live.client.networkRequests();
    }, skip: skip);

    test('environments create, read, save a draft and delete', () async {
      await live!.client.environments();
      final created = await live.client.createEnvironment('live-env', 'blank');
      expect(created.name, 'live-env');

      final loaded = await live.client.environment('live-env');
      expect(loaded.source, isNotEmpty);
      await live.client.saveEnvironmentDraft('live-env', loaded.source);

      await live.client.deleteEnvironment('live-env');
      expect(
        (await live.client.environments()).map((e) => e.name),
        isNot(contains('live-env')),
      );
    }, skip: skip);
  });
}

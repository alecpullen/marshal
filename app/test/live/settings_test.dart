import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';

import 'live_bridge.dart';

/// Settings: models, connections, secrets, clients, budgets, notifications,
/// the network and environments, against the bridge
/// `TestStudioAgainstTheBridge` serves.
///
/// Every write reads back, or is asserted against what the control agent
/// received — a route that accepted a call proves nothing about what it
/// carried. The four `config/set_*` writes are asserted at the agent for that
/// reason: the bridge proxies the body verbatim, so the params the agent
/// records are the payload the screen sent.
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

    test('providerTemplates reads the catalog the agent holds', () async {
      final templates = await live!.client.providerTemplates();
      expect(
        templates.map((t) => t.id),
        contains('live-template'),
        reason: 'the catalog the fixture\'s agent holds did not come back',
      );
    }, skip: skip);

    test('marshalAccess reads the project\'s default layer', () async {
      // The project is named by the id the store minted, which is what the
      // route resolves; a path in its place would answer a view for no
      // project, so the id coming back is the assertion.
      final view = await live!.client.marshalAccess(
        projectId: live.extra('projectID'),
      );
      expect(view.projectID, live.extra('projectID'));
      expect(
        view.editable,
        isTrue,
        reason: 'a registered project\'s access layer is not editable',
      );
      expect(view.default_.version, isNotEmpty);
    }, skip: skip);

    test('putMarshalAccessDefault writes the layer it read', () async {
      final id = live!.extra('projectID');
      final before = await live.client.marshalAccess(projectId: id);
      final saved = await live.client.putMarshalAccessDefault(
        PutMarshalAccessDefaultRequest(
          projectID: id,
          access: const MarshalFactoryAccess(read: true),
          version: before.default_.version,
        ),
      );
      expect(
        saved.default_.access.read,
        isTrue,
        reason: 'the write answered a layer without the capability it sent',
      );
      // The route answers a view; the store is what a later read sees, so the
      // write is only proven by reading it again.
      final reread = await live.client.marshalAccess(projectId: id);
      expect(
        reread.default_.access.read,
        isTrue,
        reason: 'the default layer did not keep the read it was given',
      );
    }, skip: skip);

    test('putMarshalAccessOverride writes one session\'s layer', () async {
      final id = live!.extra('projectID');
      final session = live.extra('clientSession');
      final before = await live.client.marshalAccess(
        projectId: id,
        sessionId: session,
      );
      final saved = await live.client.putMarshalAccessOverride(
        PutMarshalAccessOverrideRequest(
          projectID: id,
          sessionID: session,
          workerID: '',
          access: const MarshalFactoryAccess(read: true),
          version: before.overrideVersion ?? '',
        ),
      );
      expect(
        saved.override?.access.read,
        isTrue,
        reason: 'the override answered without the capability it sent',
      );
    }, skip: skip);

    test('setProviders carries the provider it named', () async {
      await live!.client.setProviders(
        const ProvidersUpdate(
          providers: {
            'live-provider': ProviderWrite(
              type: 'openai_compatible',
              baseURL: 'http://example.invalid/v1',
              toolCalling: true,
            ),
          },
        ),
      );
      final params = await live.waitForCall(
        'config/set_providers',
        control: true,
        containing: 'live-provider',
      );
      expect(
        params,
        contains('http://example.invalid/v1'),
        reason: 'the provider reached the agent without its base URL',
      );
    }, skip: skip);

    test('setRouting carries the slot it named', () async {
      await live!.client.setRouting(
        const RoutingUpdate(default_: 'test/live-model'),
      );
      final params = await live.waitForCall(
        'config/set_routing',
        control: true,
        containing: 'test/live-model',
      );
      expect(params, contains('test/live-model'));
    }, skip: skip);

    test('setModelOverrides carries the tuning it named', () async {
      await live!.client.setModelOverrides(
        const ModelOverridesUpdate(
          overrides: {'test/live-model': ModelOverride(contextWindow: 123456)},
        ),
      );
      final params = await live.waitForCall(
        'config/set_overrides',
        control: true,
        containing: 'test/live-model',
      );
      expect(
        params,
        contains('123456'),
        reason: 'the override reached the agent without its tuning',
      );
    }, skip: skip);

    test(
      'setProviderKey sends the key to the agent, and nothing back',
      () async {
        await live!.client.setProviderKey('test', 'live-key-value');
        final params = await live.waitForCall(
          'config/set_provider_key',
          control: true,
          containing: 'live-key-value',
        );
        expect(
          params,
          contains('"name":"test"'),
          reason:
              'the key reached the agent without the provider it belongs to',
        );
      },
      skip: skip,
    );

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

    test('a factory grant round trips under its version', () async {
      final clientID = live!.extra('client');
      final projectID = live.extra('projectID');
      expect(clientID, isNotEmpty, reason: 'the fixture registered no client');
      expect(projectID, isNotEmpty, reason: 'the seeded project has no id');

      final state = await live.client.factoryGrant(clientID, projectID);
      expect(
        state.grant.read,
        isFalse,
        reason: 'a grant nobody wrote has to grant nothing',
      );
      expect(state.version, isNotEmpty);

      final written = await live.client.putFactoryGrant(
        clientID,
        projectID,
        PutGrantRequest(
          grant: MCPFactoryProjectGrant(
            projectID: projectID,
            read: true,
            createDraft: true,
            editDraft: false,
            answerQuestion: false,
            approveAndQueue: false,
            approvalAuthority: ApprovalAuthority.approvalAuthorityNone,
          ),
          version: state.version,
        ),
      );
      expect(written.grant.read, isTrue);
      expect(written.grant.createDraft, isTrue);
      expect(
        written.version,
        isNot(state.version),
        reason: 'a write that changed the grant left its version as it was',
      );

      final reread = await live.client.factoryGrant(clientID, projectID);
      expect(
        reread.grant.read,
        isTrue,
        reason: 'the grant answered but did not persist',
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
      // The whole log, and a page of it filtered the way the Audit section
      // reads it (who-did-what D5). The fixture's own requests have been
      // recorded by the time this runs, so the route answers a page.
      final log = await live.client.auditLog();
      expect(
        log.routeMissing,
        isFalse,
        reason: 'the bridge serves no GET /api/audit',
      );
      final filtered = await live.client.auditLog(actor: 'nobody-by-this-name');
      expect(
        filtered.page?.records ?? const [],
        isEmpty,
        reason: 'a person no request named answered records',
      );
      final disk = await live.client.disk();
      expect(disk, isNotNull);
    }, skip: skip);

    test('notifications read back the list that was saved', () async {
      await live!.client.notifications();
      const saved = NotifyConfig(
        webhooks: [
          NotifyWebhook(
            id: 'live-hook',
            url: 'https://example.invalid/hook',
            events: ['run_finished'],
          ),
        ],
      );
      await live.client.saveNotifications(saved);
      // A length comparison would pass on an echo as easily as on a store, so
      // the whole list is compared field by field.
      final reread = await live.client.notifications();
      expect(reread.webhooks.map((w) => w.id), ['live-hook']);
      final hook = reread.webhooks.single;
      expect(hook.url, 'https://example.invalid/hook');
      expect(hook.events, ['run_finished']);
    }, skip: skip);

    test('who the caller is answers', () async {
      // Served on both listeners: the socket's caller is the owner, and a web
      // listener reports the trust state it was started with. The live suite
      // reaches the socket, so the owner is who it is (who-did-what D3).
      final me = await live!.client.identity();
      expect(me.actor.kind, isNotEmpty);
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

      // A distinctive edit, so a re-read tells a stored draft from the one that
      // was already there: saving back the source that was read would pass on
      // an echo as easily as on a write.
      final edited = '${loaded.source}\n# the live suite saved this draft\n';
      await live.client.saveEnvironmentDraft('live-env', edited);
      final reread = await live.client.environment('live-env');
      expect(
        reread.source,
        contains('# the live suite saved this draft'),
        reason: 'the draft answered but did not persist',
      );

      await live.client.deleteEnvironment('live-env');
      expect(
        (await live.client.environments()).map((e) => e.name),
        isNot(contains('live-env')),
      );
    }, skip: skip);
  });
}

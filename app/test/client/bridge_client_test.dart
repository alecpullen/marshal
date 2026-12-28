import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/relayed_transport.dart';
import 'package:marshal_app/src/client/transport.dart';

import '../model/support.dart' show factoryItem;
import '../support/fake_bridge.dart';
import '../support/sockets.dart';

/// [BridgeClient] against the in-process fake bridge: one test per route, so
/// a route's path, method and decoded type are pinned without a daemon.
void main() {
  late FakeBridge fake;
  late Transport transport;
  late BridgeClient client;

  setUp(() async {
    // flutter_test's binding answers every HttpClient with 400; the fake
    // bridge is on this machine, so the real client is wanted back.
    HttpOverrides.global = null;
    final box = await socketBridge();
    fake = box.bridge;
    transport = box.transport;
    client = BridgeClient(transport);
  });

  test('a secret reference with an empty segment is never sent', () async {
    // Sent, `git//x` would be a path the daemon's router redirects, and a
    // browser reads a redirect as a sign-out.
    for (final ref in ['vault:git//x', 'vault:git/./x', 'vault:git/../x']) {
      expect(() => client.putSecret(ref, 'v'), throwsArgumentError);
      expect(() => client.deleteSecret(ref), throwsArgumentError);
    }
    expect(fake.requests, isEmpty);
  });

  test('daemon reads the daemon document', () async {
    fake.reply(
      'GET',
      '/api/daemon',
      const FakeReply(
        200,
        body:
            '{"version":"0.9.1","profile":"local","pid":42,'
            '"startedAt":1763300000000,"socket":"/tmp/daemon.sock",'
            '"projects":["/home/u/src/marshal"],"pinned":[],"children":[]}',
      ),
    );

    final info = await client.daemon();

    expect(info.version, '0.9.1');
    expect(info.socket, '/tmp/daemon.sock');
    expect(fake.requests.single.method, 'GET');
    expect(fake.requests.single.uri, '/api/daemon');
  });

  test('hosts reads /api/hosts', () async {
    fake.reply(
      'GET',
      '/api/hosts',
      const FakeReply(
        200,
        body:
            '{"hosts":[{"name":"laptop","ssh":"me@laptop","state":"live",'
            '"socket":"/tmp/laptop.sock","since":1763300000000},'
            '{"name":"build","ssh":"me@build","state":"down",'
            '"socket":"/tmp/build.sock","lastError":"connection refused",'
            '"since":1763300060000}]}',
      ),
    );

    final reported = await client.hosts();

    expect(reported.hosts, hasLength(2));
    expect(reported.hosts.first.name, 'laptop');
    expect(reported.hosts.first.ssh, 'me@laptop');
    expect(reported.hosts.first.state, HostState.hostLive);
    expect(reported.hosts.first.socket, '/tmp/laptop.sock');
    expect(reported.hosts.first.lastError, isNull);
    expect(reported.hosts.first.since, 1763300000000);
    // A host whose tunnel is down is still listed: its last error is why, and
    // the row stays so the person can see it rather than lose the host.
    expect(reported.hosts.last.name, 'build');
    expect(reported.hosts.last.ssh, 'me@build');
    expect(reported.hosts.last.state, HostState.hostDown);
    expect(reported.hosts.last.socket, '/tmp/build.sock');
    expect(reported.hosts.last.lastError, 'connection refused');
    expect(fake.requests.single.method, 'GET');
    expect(fake.requests.single.uri, '/api/hosts');
  });

  test('the pictures route treats a mux 404 as no pictures and a vanished item as a failure', () async {
    // An older bridge has no handler, so its mux answers a plain 404 with a
    // body that is not the route's error: the Studio draws nothing.
    expect(await client.factoryItemPictures('item-1'), isNull);

    // The route's own answer names the item it could not find: that is a real
    // failure the screen reports with another try.
    fake.reply(
      'GET',
      '/api/factory/items/item-1/pictures',
      const FakeReply(404, body: '{"error":"unknown factory item"}'),
    );
    await expectLater(
      client.factoryItemPictures('item-1'),
      throwsA(
        isA<BridgeFailure>()
            .having((failure) => failure.status, 'status', 404)
            .having(
              (failure) => failure.message,
              'message',
              'unknown factory item',
            ),
      ),
    );
  });

  test('the second-look route treats a mux 404 as no answer and a vanished item as a failure', () async {
    expect(await client.factorySecondLook('item-1'), isNull);

    fake.reply(
      'GET',
      '/api/factory/items/item-1/second-look',
      const FakeReply(404, body: '{"error":"unknown factory item"}'),
    );
    await expectLater(
      client.factorySecondLook('item-1'),
      throwsA(
        isA<BridgeFailure>()
            .having((failure) => failure.status, 'status', 404)
            .having(
              (failure) => failure.message,
              'message',
              'unknown factory item',
            ),
      ),
    );
  });

  test('similarModels asks for the matches of one model', () async {
    fake.reply(
      'GET',
      '/api/models/similar',
      const FakeReply(
        200,
        body:
            '{"model":"alpha/model","matches":[{"model":"beta/model",'
            '"name":"Model","match":"build"}]}',
      ),
    );

    final matches = await client.similarModels('alpha/model');

    expect(matches.model, 'alpha/model');
    expect(matches.matches, hasLength(1));
    expect(matches.matches.first.model, 'beta/model');
    expect(matches.matches.first.match, 'build');
    expect(fake.requests.single.method, 'GET');
    expect(fake.requests.single.uri, '/api/models/similar?model=alpha%2Fmodel');
  });

  test('providerTemplates reads the catalog as a list', () async {
    fake.reply(
      'GET',
      '/api/models/templates',
      const FakeReply(
        200,
        body:
            '[{"id":"lmstudio","label":"LM Studio","type":"openai",'
            '"baseUrl":"http://localhost:1234/v1","local":true,'
            '"toolCalling":true,"models":["qwen3-8b"]},'
            '{"id":"openai","label":"OpenAI","type":"openai",'
            '"keyEnv":"OPENAI_API_KEY","keyHint":"sk-..."}]',
      ),
    );

    final templates = await client.providerTemplates();

    expect(templates, hasLength(2));
    expect(templates.first.id, 'lmstudio');
    expect(templates.first.local, isTrue);
    expect(templates.first.baseURL, 'http://localhost:1234/v1');
    expect(templates.first.models, ['qwen3-8b']);
    expect(templates.last.keyEnv, 'OPENAI_API_KEY');
    expect(templates.last.local, isNull);
    expect(fake.requests.single.method, 'GET');
    expect(fake.requests.single.uri, '/api/models/templates');
  });

  test('addHost posts the host and reads the list', () async {
    fake.reply(
      'POST',
      '/api/hosts',
      const FakeReply(
        201,
        body:
            '{"hosts":[{"name":"laptop","ssh":"me@laptop","state":"live",'
            '"socket":"/tmp/laptop.sock","since":1763300000000}]}',
      ),
    );

    final list = await client.addHost(
      const HostAdd(name: 'laptop', ssh: 'me@laptop'),
    );

    // The answer is the list the daemon left, which is what a row is read
    // from: the add itself says nothing else.
    expect(list.hosts, hasLength(1));
    expect(list.hosts.single.name, 'laptop');
    expect(list.hosts.single.ssh, 'me@laptop');
    expect(fake.requests.single.method, 'POST');
    expect(fake.requests.single.uri, '/api/hosts');
    final body = jsonDecode(fake.requests.single.body) as Map<String, dynamic>;
    expect(body, containsPair('ssh', 'me@laptop'));
    expect(body, containsPair('name', 'laptop'));
  });

  test('removeHost deletes by name', () async {
    fake.reply(
      'DELETE',
      '/api/hosts/laptop',
      const FakeReply(200, body: '{"hosts":[]}'),
    );

    final list = await client.removeHost('laptop');

    expect(list.hosts, isEmpty);
    expect(fake.requests.single.method, 'DELETE');
    expect(fake.requests.single.uri, '/api/hosts/laptop');
  });

  test('removeHost escapes a name that needs it', () async {
    // The name is a path segment, so one with a space in it is encoded rather
    // than read as a different route: nothing else pins the escaping.
    fake.reply(
      'DELETE',
      '/api/hosts/a%20b',
      const FakeReply(200, body: '{"hosts":[]}'),
    );

    await client.removeHost('a b');

    expect(fake.requests.single.method, 'DELETE');
    expect(fake.requests.single.uri, '/api/hosts/a%20b');
  });

  test('convert posts the version and no factory request', () async {
    fake.reply(
      'POST',
      '/api/factory/working-drafts/wd-1/convert',
      const FakeReply(
        200,
        body:
            '{"draft":{"id":"wd-1","projectRoot":"/p","version":4,'
            '"state":"converted","content":{"title":"t","plan":"p",'
            '"spec":"s","repoId":"repo-1","targetBranchOverride":"",'
            '"workspaceOverride":"","implementerOverride":"",'
            '"reviewerOverride":"","reviewerInstructions":"",'
            '"maxRoundsOverride":"","ciPollOverride":"","ciWaitOverride":"",'
            '"checksMode":"none","expectedChecksText":"","native":true,'
            '"nativeChosen":true,"implementerAuto":false,'
            '"noRequiredCiAcknowledged":true},'
            '"updatedAt":"2026-12-03T00:00:00Z"}}',
      ),
    );

    final conversion = await client.convertWorkingDraft(
      'wd-1',
      const WorkingDraftConvertRequest(
        requestID: 'convert-1',
        expectedVersion: 2,
        settingsVersion: '"etag":"digest"',
      ),
    );

    // A request that names no factory request accepts the bridge's own reading
    // of the draft, so the field is absent rather than null: the bridge's
    // decoder refuses a body it does not know, and a null names an explicit
    // request the server would have to compare against.
    expect(conversion.item, isNull);
    expect(conversion.draft.state, 'converted');
    expect(fake.requests.single.method, 'POST');
    expect(
      fake.requests.single.uri,
      '/api/factory/working-drafts/wd-1/convert',
    );
    final body = jsonDecode(fake.requests.single.body) as Map<String, dynamic>;
    expect(body, containsPair('requestId', 'convert-1'));
    expect(body, containsPair('expectedVersion', 2));
    expect(body, containsPair('settingsVersion', '"etag":"digest"'));
    expect(body.containsKey('factoryRequest'), isFalse);
  });

  test('convert reads the item when there is one', () async {
    fake.reply(
      'POST',
      '/api/factory/working-drafts/wd-1/convert',
      const FakeReply(
        200,
        body:
            '{"draft":{"id":"wd-1","projectRoot":"/p","version":4,'
            '"state":"converted","factoryItemId":"item-9","content":{'
            '"title":"t","plan":"p","spec":"s","repoId":"repo-1",'
            '"targetBranchOverride":"","workspaceOverride":"",'
            '"implementerOverride":"","reviewerOverride":"",'
            '"reviewerInstructions":"","maxRoundsOverride":"",'
            '"ciPollOverride":"","ciWaitOverride":"","checksMode":"none",'
            '"expectedChecksText":"","native":true,"nativeChosen":true,'
            '"implementerAuto":false,"noRequiredCiAcknowledged":true},'
            '"updatedAt":"2026-12-03T00:00:00Z"},'
            '"item":{"id":"item-9","title":"t","draft":{"requestId":"wd-abc",'
            '"title":"t","plan":"p","spec":"s","config":{"repoId":"repo-1",'
            '"projectRoot":"/p","hostId":"local","targetBranch":"main",'
            '"workspace":"","native":true,"implementerRouting":null,'
            '"reviewerRouting":null,"reviewerInstructions":"",'
            '"implementerAuto":false,"expectedChecks":[],'
            '"noRequiredCiAcknowledged":true,"maxRounds":0,'
            '"ciPollSeconds":0,"ciWaitSeconds":0}},'
            '"repoId":"repo-1","projectRoot":"/p","hostId":"local",'
            '"branch":"main","baseSha":"","state":"draft",'
            '"version":1,"approvals":[],"rounds":[],"workers":[],'
            '"effects":[],"prs":[],"grants":[],"history":[],"decision":null,'
            '"stage":"","proposals":[],"createdAt":"2026-12-03T00:00:00Z",'
            '"approvedAt":"0001-01-01T00:00:00Z",'
            '"updatedAt":"2026-12-03T00:00:00Z"}}',
      ),
    );

    final conversion = await client.convertWorkingDraft(
      'wd-1',
      const WorkingDraftConvertRequest(
        requestID: 'convert-1',
        expectedVersion: 2,
        settingsVersion: '',
      ),
    );

    expect(conversion.item?.id, 'item-9');
    expect(conversion.draft.factoryItemID, 'item-9');
  });

  test('agents decodes every agent', () async {
    fake.reply(
      'GET',
      '/api/agents',
      const FakeReply(
        200,
        body:
            '[{"id":"a-1","project":"/home/u/src/marshal",'
            '"status":"awaiting-approval",'
            '"updatedAt":"2026-11-17T04:00:00Z"}]',
      ),
    );

    final agents = await client.agents();

    expect(agents, hasLength(1));
    expect(agents.single.id, 'a-1');
    expect(agents.single.status, AgentState.agentAwaitingApproval);
    expect(fake.requests.single.uri, '/api/agents');
  });

  test('projects decodes every project', () async {
    fake.reply(
      'GET',
      '/api/projects',
      const FakeReply(
        200,
        body:
            '[{"root":"/home/u/src/marshal","available":true,'
            '"trust":"trusted","isolation":"available"}]',
      ),
    );

    final projects = await client.projects();

    expect(projects.single.root, '/home/u/src/marshal');
    expect(projects.single.trust, TrustState.trustTrusted);
    expect(fake.requests.single.uri, '/api/projects');
  });

  test('access reads by project id', () async {
    fake.reply(
      'GET',
      '/api/marshal/access',
      const FakeReply(
        200,
        body:
            '{"state":"connected","projectId":"p-alpha",'
            '"default":{"access":{"read":true},"version":"v1"},'
            '"effective":{"read":true},'
            '"source":{"project":"default"},"editable":true}',
      ),
    );

    final view = await client.marshalAccess(projectId: 'p-alpha');

    expect(view.state, 'connected');
    expect(view.default_.access.read, isTrue);
    expect(view.default_.version, 'v1');
    expect(view.editable, isTrue);
    // The route is keyed by the daemon's opaque id, never a root or a path.
    expect(fake.requests.single.uri, '/api/marshal/access?projectId=p-alpha');
  });

  test('a default write names its version', () async {
    fake.reply(
      'PUT',
      '/api/marshal/access/default',
      const FakeReply(
        200,
        body:
            '{"state":"connected","projectId":"p-alpha",'
            '"default":{"access":{"createDraft":true},"version":"v2"},'
            '"effective":{"createDraft":true},"editable":true}',
      ),
    );

    final view = await client.putMarshalAccessDefault(
      PutMarshalAccessDefaultRequest(
        projectID: 'p-alpha',
        access: MarshalFactoryAccess(createDraft: true),
        version: 'v1',
      ),
    );

    final put = fake.requests.single;
    expect(put.method, 'PUT');
    expect(put.uri, '/api/marshal/access/default');
    final body = jsonDecode(put.body) as Map<String, dynamic>;
    expect(body['projectId'], 'p-alpha');
    expect(body['version'], 'v1', reason: 'a write is conditional');
    expect((body['access'] as Map)['createDraft'], isTrue);
    expect(
      body['access'],
      isNot(contains('read')),
      reason: 'an unset field inherits rather than being written false',
    );
    expect(view.default_.version, 'v2');
  });

  test('inbox decodes the queue and its groups', () async {
    fake.reply(
      'GET',
      '/api/inbox',
      const FakeReply(
        200,
        body:
            '{"groups":{"needsYou":["a-1"],"running":[],"ready":[],'
            '"earlier":[]},"queue":[]}',
      ),
    );

    final inbox = await client.inbox();

    expect(inbox.groups.needsYou, ['a-1']);
    expect(inbox.queue, isEmpty);
    expect(fake.requests.single.uri, '/api/inbox');
  });

  test('pending lists the submissions waiting on a decision', () async {
    fake.reply(
      'GET',
      '/api/pending',
      const FakeReply(
        200,
        body:
            '[{"auto":true,"clientId":"c-1",'
            '"createdAt":"2026-11-17T04:40:00Z",'
            '"expiresAt":"2026-11-17T05:40:00Z","id":"s-1","mode":"act",'
            '"origin":"tui","plan":"docs/plan.md","prompt":"fix",'
            '"ref":"refs/heads/main","repoId":"r-1","title":"Fix it"}]',
      ),
    );

    final pending = await client.pending();

    expect(pending.single.id, 's-1');
    expect(pending.single.title, 'Fix it');
    expect(fake.requests.single.uri, '/api/pending');
  });

  test('answerPermission posts the decision to its tool call', () async {
    fake.reply('POST', '/api/permissions/tc-1', const FakeReply(200));

    await client.answerPermission(
      'tc-1',
      Decision(approved: true, edited: 'rm -rf ./build'),
    );

    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/permissions/tc-1');
    expect(request.body, '{"approved":true,"edited":"rm -rf ./build"}');
  });

  test('answerPermission names the session when it has one', () async {
    fake.reply('POST', '/api/permissions/tc-1', const FakeReply(200));

    await client.answerPermission(
      'tc-1',
      Decision(approved: true),
      sessionId: 'sess 1',
    );

    expect(fake.requests.single.uri, '/api/permissions/tc-1?sessionId=sess+1');
  });

  test('answerQuestion names the session when it has one', () async {
    fake.reply('POST', '/api/questions/q-1', const FakeReply(200));

    await client.answerQuestion(
      'q-1',
      Answers(declined: true),
      sessionId: 'sess_1',
    );

    expect(fake.requests.single.uri, '/api/questions/q-1?sessionId=sess_1');
  });

  test('answerQuestion posts the answers to its question', () async {
    fake.reply('POST', '/api/questions/q-1', const FakeReply(200));

    await client.answerQuestion(
      'q-1',
      Answers(
        answers: [Answer(question: 'Which branch?', answer: 'main')],
      ),
    );

    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/questions/q-1');
    expect(
      request.body,
      '{"answers":[{"question":"Which branch?","answer":"main"}]}',
    );
  });

  test('approveIntake reads the agent it started', () async {
    fake.reply(
      'POST',
      '/api/pending/s-1/approve',
      const FakeReply(200, body: '{"agentId":"a-1","status":"spawning"}'),
    );

    final result = await client.approveIntake('s-1');

    expect(result.agentID, 'a-1');
    expect(result.status, 'spawning');
    expect(fake.requests.single.method, 'POST');
    expect(fake.requests.single.uri, '/api/pending/s-1/approve');
  });

  test('denyIntake posts the denial', () async {
    fake.reply(
      'POST',
      '/api/pending/s-1/deny',
      const FakeReply(200, body: '{"status":"denied"}'),
    );

    await client.denyIntake('s-1');

    expect(fake.requests.single.method, 'POST');
    expect(fake.requests.single.uri, '/api/pending/s-1/deny');
  });

  test('budgets decodes the report', () async {
    fake.reply(
      'GET',
      '/api/budgets',
      const FakeReply(
        200,
        body:
            '{"budgets":{"dailyUsd":10.0,"perAgentUsd":2.0,'
            '"onDailyCap":"pause","onAgentCap":"pause"},'
            '"daily":{"day":"2026-11-17","spentUsd":1.5,"blocked":false},'
            '"agents":[],"loaded":true}',
      ),
    );

    final report = await client.budgets();

    expect(report.loaded, isTrue);
    expect(report.daily.day, '2026-11-17');
    expect(report.budgets.dailyUSD, 10.0);
    expect(fake.requests.single.uri, '/api/budgets');
  });

  test('planUsage reads the plan usage route', () async {
    fake.reply(
      'GET',
      '/api/models/usage',
      const FakeReply(
        200,
        body:
            '{"providers":[{"provider":"codex","plan":"plus",'
            '"windows":[{"label":"5 hours","used":0.5,'
            '"resetsAt":"2026-12-13T12:00:00Z"}],'
            '"observedAt":"2026-12-13T10:00:00Z","source":"response"},'
            '{"provider":"ollama-cloud","windows":[{"label":"month",'
            '"used":0.28,"limited":true}],'
            '"balances":[{"label":"included",'
            '"remaining":72.5,"allowance":100,"currency":"USD"}],'
            '"error":"the endpoint answered 503"}]}',
      ),
    );

    final usage = await client.planUsage();

    expect(usage.providers.map((entry) => entry.provider), [
      'codex',
      'ollama-cloud',
    ]);
    final codex = usage.providers.first;
    expect(codex.plan, 'plus');
    expect(codex.observedAt, '2026-12-13T10:00:00Z');
    expect(codex.windows!.single.label, '5 hours');
    expect(codex.windows!.single.used, 0.5);
    expect(codex.windows!.single.limited, isNull);
    expect(codex.balances, isNull);
    // The failed poll keeps its last good reading in view, with the error
    // beside it, so a client shows a stale number rather than an empty meter.
    final ollama = usage.providers.last;
    expect(ollama.windows!.single.limited, isTrue);
    expect(ollama.balances!.single.remaining, 72.5);
    expect(ollama.balances!.single.allowance, 100);
    expect(ollama.error, 'the endpoint answered 503');
    expect(fake.requests.single.method, 'GET');
    expect(fake.requests.single.uri, '/api/models/usage');
  });

  test('chooseProviderShare posts the choice and decodes the day', () async {
    fake.reply(
      'POST',
      '/api/models/usage/share',
      const FakeReply(
        200,
        body:
            '{"providers":[{"provider":"codex","windows":[{"label":"week",'
            '"used":0.5,"resetsAt":"2026-12-20T00:00:00Z"}],'
            '"observedAt":"2026-12-13T10:00:00Z","source":"response",'
            '"day":{"window":"week","on":true,"share":0.15,"room":0.3,'
            '"today":0.2,"later":0.1,"daysLeft":4,"used":false,'
            '"until":"2026-12-14T00:00:00Z"}}]}',
      ),
    );

    final answer = await client.chooseProviderShare(
      const ProviderShareRequest(provider: 'codex', action: 'more'),
    );

    expect(answer.providers.single.provider, 'codex');
    final day = answer.providers.single.day!;
    expect(day.window, 'week');
    expect(day.on, isTrue);
    expect(day.share, 0.15);
    expect(day.room, 0.3);
    expect(day.today, 0.2);
    expect(day.later, 0.1);
    expect(day.daysLeft, 4);
    expect(day.used, isFalse);
    expect(day.until, '2026-12-14T00:00:00Z');
    expect(fake.requests.single.method, 'POST');
    expect(fake.requests.single.uri, '/api/models/usage/share');
    expect(jsonDecode(fake.requests.single.body), {
      'provider': 'codex',
      'action': 'more',
    });
  });

  test('recentPrompts decodes the prompts', () async {
    fake.reply(
      'GET',
      '/api/prompts/recent',
      const FakeReply(200, body: '{"prompts":["fix the login bug"]}'),
    );

    final recent = await client.recentPrompts();

    expect(recent.prompts, ['fix the login bug']);
    expect(fake.requests.single.uri, '/api/prompts/recent');
  });

  test('recipes decodes the bridge store', () async {
    fake.reply(
      'GET',
      '/api/recipes',
      const FakeReply(
        200,
        body:
            '[{"name":"fix-a-bug","title":"Fix a bug","kind":"prompt",'
            '"prompt":"Find the bug and add a test.","builtin":true}]',
      ),
    );

    final recipes = await client.recipes();

    expect(recipes.single.name, 'fix-a-bug');
    expect(recipes.single.title, 'Fix a bug');
    expect(recipes.single.prompt, contains('add a test'));
    expect(recipes.single.builtin, isTrue);
    expect(fake.requests.single.uri, '/api/recipes');
  });

  test('preview reads the URL the route answers', () async {
    fake.reply(
      'POST',
      '/api/agents/a-1/preview/5173',
      const FakeReply(
        200,
        body: '{"url":"http://127.0.0.1:5173/preview/t-1/"}',
      ),
    );

    final url = await client.preview('a-1', 5173);

    expect(url, 'http://127.0.0.1:5173/preview/t-1/');
    expect(fake.requests.single.method, 'POST');
    expect(fake.requests.single.uri, '/api/agents/a-1/preview/5173');
  });

  test('a preview names the client’s preview origin', () async {
    // A link the route answers with has to open on this machine, so a client
    // that reaches the host's preview listener through a forwarded loopback
    // port says which one it is, and the bridge builds the URL from that.
    final remote = BridgeClient(
      transport,
      previewOrigin: 'http://localhost:54400',
    );
    fake.reply(
      'POST',
      '/api/agents/a-1/preview/5173',
      const FakeReply(
        200,
        body: '{"url":"http://localhost:54400/preview/t-1/"}',
      ),
    );

    expect(
      await remote.preview('a-1', 5173),
      'http://localhost:54400/preview/t-1/',
    );
    expect(
      fake.requests.single.headers[previewOriginHeader.toLowerCase()],
      'http://localhost:54400',
      reason: 'the port the host forwards is the origin the link is built on',
    );
  });

  test('a preview without an origin sends no header', () async {
    // The local daemon's previews open on this machine already, so a client
    // with no forwarded port names nothing and the bridge keeps its own answer.
    fake.reply(
      'POST',
      '/api/agents/a-1/preview/5173',
      const FakeReply(200, body: '{"url":"http://127.0.0.1:5173/x/"}'),
    );

    await client.preview('a-1', 5173);

    expect(
      fake.requests.single.headers,
      isNot(contains(previewOriginHeader.toLowerCase())),
      reason: 'a client with no origin names none',
    );
  });

  test('a non-preview call sends no preview origin header', () async {
    // The origin is the preview route's business alone (web/bridge/preview.go
    // reads it from that request): a client that has one must not let it ride
    // on every call, or each route would read a header only previews answer.
    final remote = BridgeClient(
      transport,
      previewOrigin: 'http://localhost:54400',
    );
    fake.reply(
      'GET',
      '/api/daemon',
      const FakeReply(
        200,
        body:
            '{"version":"0.9.1","profile":"local","pid":42,'
            '"startedAt":1763300000000,"socket":"/tmp/daemon.sock",'
            '"projects":[],"pinned":[],"children":[]}',
      ),
    );

    await remote.daemon();

    expect(fake.requests.single.uri, '/api/daemon');
    expect(
      fake.requests.single.headers,
      isNot(contains(previewOriginHeader.toLowerCase())),
      reason: 'only a preview names the origin it is reached through',
    );
  });

  test('a preview answer that names no url yields no URL', () async {
    // The route answers {"url": …} and nothing else (web/bridge/preview.go):
    // a body that names some other key is not a URL this client can use, so
    // it must not be read as one.
    fake.reply(
      'POST',
      '/api/agents/a-1/preview/5173',
      const FakeReply(200, body: '{"previewUrl":"http://stale.example/"}'),
    );

    expect(await client.preview('a-1', 5173), '');
  });

  test('issues asks the repo route, escaping the id', () async {
    fake.reply(
      'GET',
      '/api/repos/owner%2Fname/issues',
      const FakeReply(
        200,
        body:
            '[{"Number":42,"Title":"Fix the login redirect",'
            '"Body":"The return path is lost.",'
            '"URL":"https://example.test/issues/42","Labels":["bug"]}]',
      ),
    );

    final issues = await client.issues('owner/name');

    expect(issues.single.number, 42);
    expect(issues.single.title, 'Fix the login redirect');
    expect(issues.single.labels, ['bug']);
    expect(fake.requests.single.uri, '/api/repos/owner%2Fname/issues');
  });

  test('fleetEvents streams the bridge events', () async {
    // The fake keys a stream by path, so the query is asserted on the recorded
    // request below: the fleet stream is the query-selected view of this route,
    // and without `stream=fleet` the bridge reads it as a session's stream and
    // refuses it.
    final frames = fake.stream('GET', '/api/events');
    frames.write('id: 9\n');
    frames.write('data: {"kind":"activity"}\n');
    frames.write('\n');

    final stream = client.fleetEvents();
    addTearDown(stream.stop);
    final first = Completer<StreamEvent>();
    stream.events.listen((event) {
      if (!first.isCompleted) first.complete(event);
    });
    stream.start();

    final event = await first.future.timeout(const Duration(seconds: 5));
    expect(event.id, 9);
    expect(event.data, '{"kind":"activity"}');
    expect(fake.requests.last.uri, '/api/events?stream=fleet');
  });

  test('an automatic-fixing write names the ETag it read', () async {
    // The settings route is a conditional write: the ETag a GET returns is
    // what names the version the PUT was decided against, so a save that read
    // the document before another one wrote it is refused rather than
    // silently overwriting it (web/bridge/projects.go).
    final tag = '"${'a' * 64}"';
    fake
      ..reply(
        'GET',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: {'content-type': 'application/json', 'etag': tag},
          body:
              '{"workspace":"alpha","automations":'
              '{"ciFixer":{"enabled":true},"autoFix":false}}',
        ),
      )
      ..reply(
        'PUT',
        '/api/projects/settings',
        const FakeReply(200, body: '{"workspace":"alpha"}'),
      );

    await client.setProjectAutoFix('/home/u/alpha', true);

    final put = fake.requests.lastWhere((r) => r.method == 'PUT');
    expect(put.headers['if-match'], tag);
    expect(put.uri, contains('root=%2Fhome%2Fu%2Falpha'));
    final body = jsonDecode(put.body) as Map<String, dynamic>;
    expect(body['workspace'], 'alpha', reason: 'the document is sent whole');
    expect((body['automations'] as Map)['ciFixer'], {
      'enabled': true,
    }, reason: 'the other automations survive');
    expect((body['automations'] as Map)['autoFix'], isTrue);
  });

  test('a settings write that loses the race applies its change to the '
      'winner and retries once', () async {
    final read = '"${'1' * 64}"';
    final won = '"${'2' * 64}"';
    fake
      // The document as this save read it...
      ..replyOnce(
        'GET',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: {'content-type': 'application/json', 'etag': read},
          body: '{"automations":{"ciFixer":{"enabled":false}}}',
        ),
      )
      // ...and, when the refusal sends it back to read again, the value that
      // won and the ETag naming it.
      ..replyOnce(
        'GET',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: {'content-type': 'application/json', 'etag': won},
          body:
              '{"workspace":"beta","automations":'
              '{"ciFixer":{"enabled":true}}}',
        ),
      )
      // Another save got there first: 412, changing nothing.
      ..replyOnce(
        'PUT',
        '/api/projects/settings',
        const FakeReply(
          412,
          headers: {'content-type': 'application/json'},
          body: '{"workspace":"beta"}',
        ),
      )
      ..reply(
        'PUT',
        '/api/projects/settings',
        const FakeReply(200, body: '{"workspace":"beta"}'),
      );

    await client.setProjectAutoFix('/home/u/alpha', true);

    final puts = fake.requests.where((r) => r.method == 'PUT').toList();
    expect(puts, hasLength(2), reason: 'it retries once, and no more');
    expect(puts.first.headers['if-match'], read);
    expect(puts.last.headers['if-match'], won);
    final body = jsonDecode(puts.last.body) as Map<String, dynamic>;
    expect(
      body['workspace'],
      'beta',
      reason: 'the change is made to the document that won, not the stale one',
    );
    expect((body['automations'] as Map)['ciFixer'], {
      'enabled': true,
    }, reason: 'the save that won is not overwritten');
    expect((body['automations'] as Map)['autoFix'], isTrue);
  });

  test('a settings read then write names the tag it read', () async {
    // The project page's own loop: projectSettings reads the document and the
    // ETag that names it, and putProjectSettings writes it back naming that
    // tag. A write that omitted If-Match would overwrite a change made after
    // the read, which is what the page promises it will not do
    // (web/bridge/projects.go).
    final read = '"${'d' * 64}"';
    final won = '"${'e' * 64}"';
    fake
      ..reply(
        'GET',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: {'content-type': 'application/json', 'etag': read},
          body:
              '{"workspace":"alpha","intake":{"repoId":"repo-1"},'
              '"automations":{"autoFix":false}}',
        ),
      )
      ..reply(
        'PUT',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: {'content-type': 'application/json', 'etag': won},
          body:
              '{"workspace":"alpha","intake":{"repoId":"repo-1"},'
              '"automations":{"autoFix":true}}',
        ),
      );

    final current = await client.projectSettings('/home/u/alpha');
    expect(current.etag, read);

    final written = await client.putProjectSettings(
      '/home/u/alpha',
      current.settings,
      etag: current.etag,
    );

    final put = fake.requests.lastWhere((r) => r.method == 'PUT');
    expect(
      put.headers['if-match'],
      read,
      reason: 'the write names the tag its own read returned',
    );
    expect(put.uri, contains('root=%2Fhome%2Fu%2Falpha'));
    expect(jsonDecode(put.body), current.settings.toJson());
    expect(
      written.etag,
      won,
      reason: 'the new tag is what the next save is decided against',
    );
  });

  test(
    'a settings write refused twice fails with the bridge’s answer',
    () async {
      final tag = '"${'c' * 64}"';
      fake
        ..reply(
          'GET',
          '/api/projects/settings',
          FakeReply(
            200,
            headers: {'content-type': 'application/json', 'etag': tag},
            body: '{"automations":{}}',
          ),
        )
        ..reply(
          'PUT',
          '/api/projects/settings',
          FakeReply(
            412,
            headers: {'etag': tag, 'content-type': 'application/json'},
            body: '{"automations":{"ciFixer":{"enabled":true}}}',
          ),
        );

      await expectLater(
        client.setProjectAutoFix('/home/u/alpha', true),
        throwsA(
          isA<BridgeFailure>().having(
            (failure) => failure.status,
            'status',
            412,
          ),
        ),
      );
      expect(
        fake.requests.where((r) => r.method == 'PUT'),
        hasLength(2),
        reason: 'one retry is all a lost race gets',
      );
    },
  );

  test('a timeline is read with an encoded id and a UTC since', () async {
    fake.reply(
      'GET',
      '/api/factory/items/item%2Fone%20two/timeline',
      const FakeReply(
        200,
        body:
            '{"itemId":"item/one two",'
            '"since":"2026-11-17T09:00:00Z",'
            '"until":"2026-11-17T10:00:00Z",'
            '"spans":[{"kind":"working",'
            '"start":"2026-11-17T09:15:00Z",'
            '"end":"2026-11-17T09:45:00Z","effectId":"effect-1"}],'
            '"totals":{"working":1800}}',
      ),
    );

    final timeline = await client.factoryTimeline(
      'item/one two',
      since: DateTime.parse('2026-11-17T11:00:00+02:00'),
    );

    expect(timeline.itemID, 'item/one two');
    expect(timeline.spans.single.effectID, 'effect-1');
    expect(timeline.totals, {'working': 1800});
    expect(fake.requests.single.method, 'GET');
    expect(
      fake.requests.single.uri,
      '/api/factory/items/item%2Fone%20two/timeline'
      '?since=2026-11-17T09%3A00%3A00.000Z',
    );
  });

  test('a host without the route gives an empty timeline', () async {
    // The fake's unmatched-route 404 is what an older daemon's router sends:
    // it does not carry the timeline route's unknown-item error.
    final timeline = await client.factoryTimeline(
      'item-1',
      since: DateTime.utc(2026, 11, 17, 9),
    );

    expect(timeline.itemID, 'item-1');
    expect(timeline.spans, isEmpty);
    expect(timeline.totals, isEmpty);
    expect(timeline.since, isEmpty);
    expect(timeline.until, isEmpty);

    // The same status with the route's own item error is a real missing item,
    // not an older daemon, and follows factoryItem's ordinary failure path.
    fake.reply(
      'GET',
      '/api/factory/items/item-1/timeline',
      const FakeReply(404, body: '{"error":"unknown factory item"}'),
    );
    await expectLater(
      client.factoryTimeline('item-1'),
      throwsA(
        isA<BridgeFailure>()
            .having((failure) => failure.status, 'status', 404)
            .having(
              (failure) => failure.message,
              'message',
              'unknown factory item',
            ),
      ),
    );
  });

  // The capture-bound handoff route: a review posts the draft the person
  // approved, and the bridge rewrites its plan and specification from the
  // frozen snapshot. Pinning the path, the method and the decoded answer here
  // is what keeps that route from drifting behind the model's claims.
  test('a snapshot handoff posts the capture and reads the item', () async {
    const request = FactoryCreate(
      requestID: 'req-1',
      title: 'Work',
      plan: '## Task 1\nFrozen plan.\n',
      spec: 'Frozen specification.',
      config: FactoryConfig(
        repoID: 'repo-1',
        projectRoot: '/home/u/alpha',
        hostID: 'local',
        targetBranch: '',
        workspace: '',
        native: true,
        implementerRouting: null,
        reviewerRouting: null,
        reviewerInstructions: '',
        implementerAuto: true,
        expectedChecks: [],
        noRequiredCIAcknowledged: true,
        maxRounds: 3,
        ciPollSeconds: 30,
        ciWaitSeconds: 900,
      ),
      editSnapshot: EditSnapshot(
        baseCommit: 'c0ffee1',
        files: [],
        sha256: 'a1b2c3d4',
      ),
    );
    // The item the bridge answers carries the draft it stored.
    fake.reply(
      'POST',
      '/api/agents/a-1/plan/snapshots/snap-1/handoff',
      FakeReply(
        201,
        body: jsonEncode({
          'item': {
            'id': 'item-1',
            'title': 'Work',
            'state': 'draft',
            'stage': 'plan',
            'repoId': 'repo-1',
            'projectRoot': '/home/u/alpha',
            'hostId': 'local',
            'branch': 'marshal/factory/item-1',
            'baseSha': 'base-1',
            'version': 1,
            'draft': request.toJson(),
            'approvals': <Object?>[],
            'grants': <Object?>[],
            'rounds': <Object?>[],
            'workers': <Object?>[],
            'prs': <Object?>[],
            'effects': <Object?>[],
            'history': <Object?>[],
            'createdAt': '2026-11-17T04:00:00Z',
            'approvedAt': '',
            'updatedAt': '2026-11-17T04:00:00Z',
          },
        }),
      ),
    );

    final item = await client.handOffPlan('a-1', 'snap-1', request);

    expect(item.id, 'item-1');
    expect(item.state, 'draft');
    expect(fake.requests.single.method, 'POST');
    expect(
      fake.requests.single.uri,
      '/api/agents/a-1/plan/snapshots/snap-1/handoff',
    );
    // The draft the review built travels, capture included.
    final body = jsonDecode(fake.requests.single.body) as Map<String, dynamic>;
    expect(body['requestId'], 'req-1');
    expect(body['plan'], '## Task 1\nFrozen plan.\n');
    final edit = body['editSnapshot'] as Map<String, dynamic>;
    expect(edit['baseCommit'], 'c0ffee1');
    expect(edit['sha256'], 'a1b2c3d4');
    expect(edit['files'], isEmpty);
  });

  test('sessionIndex reads the index', () async {
    fake.reply(
      'GET',
      '/api/sessions/all',
      const FakeReply(
        200,
        body:
            '{"projects":[{"root":"/home/u/src/marshal",'
            '"sessions":[{"sessionId":"s-1","title":"Fix it",'
            '"updatedAt":1763300000000,"messageCount":3,'
            '"open":true,"viewers":1,"busy":false}]}]}',
      ),
    );

    final index = await client.sessionIndex();

    final project = index.projects.single;
    expect(project.root, '/home/u/src/marshal');
    final row = project.sessions.single;
    expect(row.sessionID, 's-1');
    expect(row.title, 'Fix it');
    expect(row.messageCount, 3);
    expect(row.open, isTrue);
    expect(row.viewers, 1);
    expect(row.busy, isFalse);
    expect(fake.requests.single.method, 'GET');
    expect(fake.requests.single.uri, '/api/sessions/all');
  });

  test('sessionIndex narrows to a root', () async {
    fake.reply(
      'GET',
      '/api/sessions/all',
      const FakeReply(200, body: '{"projects":[]}'),
    );

    final index = await client.sessionIndex(root: '/home/u/alpha');

    expect(index.projects, isEmpty);
    expect(
      fake.requests.single.uri,
      '/api/sessions/all?root=%2Fhome%2Fu%2Falpha',
    );
  });

  test('openSession posts load', () async {
    fake.reply('POST', '/api/sessions/s-1/load', const FakeReply(200));

    await client.openSession('s-1');

    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/sessions/s-1/load');
    expect(request.body, isEmpty);
  });

  // The external-agent surface (docs/external-agents/design.md, EA-2). The
  // daemon keeps the entries; the client only names the routes, so what these
  // pin is the path, the method, the body and the type the answer decodes to.

  test('externalAgents reads the entries, and narrows to a root', () async {
    fake.reply(
      'GET',
      '/api/external-agents',
      const FakeReply(
        200,
        body:
            '{"agents":{"claude":{"label":"Claude",'
            '"command":"claude-code-acp","args":["--acp"],'
            '"envPass":["ANTHROPIC_API_KEY"],"envNames":["ANTHROPIC_API_KEY"],'
            '"secrets":["ANTHROPIC_API_KEY"],'
            '"keys":["ANTHROPIC_API_KEY"],"ownSignIn":false,'
            '"program":"claude","programEnv":"CLAUDE_CODE_ACP",'
            '"askMode":"ask","actMode":"act","title":"Claude Code",'
            '"plans":false,'
            '"signIn":"claude login"}},'
            '"detected":[{"id":"codex","title":"Codex",'
            '"command":"codex-acp","installed":false,'
            '"missing":["codex"]}],'
            '"projects":["/home/u/alpha"],"keyStore":"keychain",'
            '"allowed":true}',
      ),
    );

    final report = await client.externalAgents(root: '/home/u/alpha');

    final claude = report.agents['claude']!;
    expect(claude.label, 'Claude');
    expect(claude.command, 'claude-code-acp');
    expect(claude.secrets, ['ANTHROPIC_API_KEY']);
    expect(claude.title, 'Claude Code');
    expect(claude.signIn, 'claude login');
    final detected = report.detected.single;
    expect(detected.id, 'codex');
    expect(detected.installed, isFalse);
    expect(detected.missing, ['codex']);
    expect(report.projects, ['/home/u/alpha']);
    expect(report.keyStore, 'keychain');
    expect(report.allowed, isTrue);
    expect(fake.requests.single.method, 'GET');
    expect(
      fake.requests.single.uri,
      '/api/external-agents?root=%2Fhome%2Fu%2Falpha',
    );

    // An answer asked about no project is the same route without the query.
    fake.reply(
      'GET',
      '/api/external-agents',
      const FakeReply(
        200,
        body: '{"agents":{},"detected":[],"projects":[],"keyStore":"file"}',
      ),
    );

    final everything = await client.externalAgents();

    expect(everything.agents, isEmpty);
    expect(everything.keyStore, 'file');
    expect(fake.requests.last.method, 'GET');
    expect(fake.requests.last.uri, '/api/external-agents');
  });

  test('setExternalAgents puts the whole set, a null removing', () async {
    fake.reply('PUT', '/api/external-agents', const FakeReply(200));

    await client.setExternalAgents(
      const ExternalAgentsUpdate(
        agents: {
          'claude': ExternalAgentWrite(
            label: 'Claude',
            command: 'claude-code-acp',
            args: ['--acp'],
            envPass: ['ANTHROPIC_API_KEY'],
            program: 'claude',
            programEnv: 'CLAUDE_CODE_ACP',
            askMode: 'ask',
            actMode: 'act',
          ),
          'old': null,
        },
      ),
    );

    final request = fake.requests.single;
    expect(request.method, 'PUT');
    expect(request.uri, '/api/external-agents');
    final body = jsonDecode(request.body) as Map<String, dynamic>;
    final agents = body['agents'] as Map<String, dynamic>;
    expect(agents['claude'], {
      'label': 'Claude',
      'command': 'claude-code-acp',
      'args': ['--acp'],
      'envPass': ['ANTHROPIC_API_KEY'],
      'program': 'claude',
      'programEnv': 'CLAUDE_CODE_ACP',
      'askMode': 'ask',
      'actMode': 'act',
    });
    // A null is how the route is told to remove an entry.
    expect(agents['old'], isNull);
  });

  test('probeExternalAgent tests a name and reads the answer', () async {
    fake.reply(
      'POST',
      '/api/external-agents/probe',
      const FakeReply(
        200,
        body:
            '{"name":"claude","version":"1.2.3",'
            '"programPath":"/usr/local/bin/claude","loadSession":true,'
            '"modes":[{"id":"ask","name":"Ask"},{"id":"act"}],'
            '"needsSignIn":false,"missingEnv":["ANTHROPIC_API_KEY"],'
            '"error":""}',
      ),
    );

    final probe = await client.probeExternalAgent(
      const AgentProbeRequest(name: 'claude'),
    );

    expect(probe.name, 'claude');
    expect(probe.version, '1.2.3');
    expect(probe.programPath, '/usr/local/bin/claude');
    expect(probe.loadSession, isTrue);
    expect(probe.modes.map((mode) => mode.id), ['ask', 'act']);
    expect(probe.modes.first.name, 'Ask');
    expect(probe.needsSignIn, isFalse);
    expect(probe.missingEnv, ['ANTHROPIC_API_KEY']);
    expect(fake.requests.single.method, 'POST');
    expect(fake.requests.single.uri, '/api/external-agents/probe');
    expect(jsonDecode(fake.requests.single.body), {'name': 'claude'});
  });

  test('allowExternalAgents puts one project root', () async {
    fake.reply('PUT', '/api/external-agents/projects', const FakeReply(200));

    await client.allowExternalAgents(
      const ExternalAgentsAllow(root: '/home/u/alpha', allowed: true),
    );

    final request = fake.requests.single;
    expect(request.method, 'PUT');
    expect(request.uri, '/api/external-agents/projects');
    expect(jsonDecode(request.body), {
      'root': '/home/u/alpha',
      'allowed': true,
    });
  });

  test('setExternalAgentSecret puts one variable, escaped', () async {
    fake.reply(
      'PUT',
      '/api/external-agents/claude/secrets/ANTHROPIC_API_KEY',
      const FakeReply(200),
    );

    await client.setExternalAgentSecret(
      'claude',
      'ANTHROPIC_API_KEY',
      'sk-ant-1',
    );

    final request = fake.requests.single;
    expect(request.method, 'PUT');
    expect(
      request.uri,
      '/api/external-agents/claude/secrets/ANTHROPIC_API_KEY',
    );
    // A name that is a path segment is encoded rather than read as a
    // different route.
    expect(jsonDecode(request.body), {'value': 'sk-ant-1'});

    fake.reply(
      'PUT',
      '/api/external-agents/a%20b/secrets/A%2FB',
      const FakeReply(200),
    );

    await client.setExternalAgentSecret('a b', 'A/B', 'v');

    expect(fake.requests.last.uri, '/api/external-agents/a%20b/secrets/A%2FB');
  });

  test('deleteExternalAgentSecret deletes one variable, escaped', () async {
    fake.reply(
      'DELETE',
      '/api/external-agents/claude/secrets/ANTHROPIC_API_KEY',
      const FakeReply(200),
    );

    await client.deleteExternalAgentSecret('claude', 'ANTHROPIC_API_KEY');

    final request = fake.requests.single;
    expect(request.method, 'DELETE');
    expect(
      request.uri,
      '/api/external-agents/claude/secrets/ANTHROPIC_API_KEY',
    );
    expect(request.body, isEmpty);

    fake.reply(
      'DELETE',
      '/api/external-agents/a%20b/secrets/A%2FB',
      const FakeReply(200),
    );

    await client.deleteExternalAgentSecret('a b', 'A/B');

    expect(fake.requests.last.uri, '/api/external-agents/a%20b/secrets/A%2FB');
  });

  // The ACP registry (docs/external-agents/design.md, D1, D2, D7 and D8). The
  // routes pass the child's answer through, so what these pin is the path, the
  // method, the body, and the type each answer decodes to.

  test('agentRegistry reads the listing and fetches nothing', () async {
    fake.reply(
      'GET',
      '/api/external-agents/registry',
      const FakeReply(
        200,
        body:
            '{"source":"https://cdn.agentclientprotocol.com/registry/v1/'
            'latest/registry.json","fetchedAt":1767225600000,'
            '"platform":"linux-x86_64","agents":[{"id":"goose",'
            '"name":"goose","version":"1.2.3","description":"an agent",'
            '"authors":["Block"],"repository":"https://github.com/block/goose",'
            '"license":"Apache-2.0","licenseUrl":"https://example.test/a",'
            '"state":"installed","archive":"https://example.test/goose.tar.gz",'
            '"sha256":"abababababababababababababababababababababababababababab'
            'abababab","installed":"1.2.3","previous":"1.2.2","agent":"goose"}],'
            '"skipped":2,"install":{"id":"goose","version":"1.2.3",'
            '"state":"downloading","received":1024,"total":4096}}',
      ),
    );

    final listing = await client.agentRegistry();

    expect(listing.platform, 'linux-x86_64');
    expect(listing.fetchedAt, 1767225600000);
    expect(listing.skipped, 2);
    final goose = listing.agents.single;
    expect(goose.id, 'goose');
    expect(goose.name, 'goose');
    expect(goose.version, '1.2.3');
    expect(goose.state, 'installed');
    expect(goose.authors, ['Block']);
    expect(goose.license, 'Apache-2.0');
    expect(goose.licenseURL, 'https://example.test/a');
    expect(goose.installed, '1.2.3');
    expect(goose.previous, '1.2.2');
    expect(goose.agent, 'goose');
    expect(listing.install!.state, 'downloading');
    expect(listing.install!.received, 1024);
    expect(listing.install!.total, 4096);

    final request = fake.requests.single;
    expect(request.method, 'GET');
    expect(request.uri, '/api/external-agents/registry');
    expect(request.body, isEmpty);
  });

  test('fetchAgentRegistry posts the fetch', () async {
    fake.reply(
      'POST',
      '/api/external-agents/registry/fetch',
      const FakeReply(
        200,
        body:
            '{"source":"https://cdn.agentclientprotocol.com/registry/v1/'
            'latest/registry.json","platform":"linux-x86_64","agents":[]}',
      ),
    );

    final listing = await client.fetchAgentRegistry();

    expect(listing.agents, isEmpty);
    expect(listing.platform, 'linux-x86_64');
    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/external-agents/registry/fetch');
    expect(request.body, isEmpty);
  });

  test('installExternalAgent posts exactly what was confirmed', () async {
    fake.reply(
      'POST',
      '/api/external-agents/registry/install',
      const FakeReply(
        200,
        body:
            '{"id":"goose","version":"1.2.3","state":"downloading",'
            '"received":1024,"total":4096}',
      ),
    );

    final install = await client.installExternalAgent(
      const AgentInstallRequest(
        id: 'goose',
        version: '1.2.3',
        archive: 'https://example.test/goose-1.2.3.tar.gz',
        sha256: 'abababababababababababababab',
      ),
    );

    expect(install.id, 'goose');
    expect(install.state, 'downloading');
    expect(install.received, 1024);
    expect(install.total, 4096);
    expect(install.error, isNull);
    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/external-agents/registry/install');
    // The version, the address and the checksum are the ones that were shown:
    // the client sends them, and never re-derives them.
    expect(jsonDecode(request.body), {
      'id': 'goose',
      'version': '1.2.3',
      'archive': 'https://example.test/goose-1.2.3.tar.gz',
      'sha256': 'abababababababababababababab',
    });
  });

  test('agentInstall reads the progress, and a daemon with none', () async {
    fake.reply(
      'GET',
      '/api/external-agents/registry/install',
      const FakeReply(
        200,
        body:
            '{"id":"goose","version":"1.2.3","state":"done","received":900,'
            '"total":900,"agent":"goose"}',
      ),
    );

    final install = await client.agentInstall();

    expect(install!.state, 'done');
    expect(install.agent, 'goose');
    final request = fake.requests.single;
    expect(request.method, 'GET');
    expect(request.uri, '/api/external-agents/registry/install');

    // A daemon that has run no install answers null, which is not an install
    // with no fields.
    fake.reply(
      'GET',
      '/api/external-agents/registry/install',
      const FakeReply(200, body: 'null'),
    );

    expect(await client.agentInstall(), isNull);
  });

  test('cancelAgentInstall deletes the install that is running', () async {
    fake.reply(
      'DELETE',
      '/api/external-agents/registry/install',
      const FakeReply(200),
    );

    await client.cancelAgentInstall();

    final request = fake.requests.single;
    expect(request.method, 'DELETE');
    expect(request.uri, '/api/external-agents/registry/install');
    expect(request.body, isEmpty);
  });

  test('rollbackExternalAgent posts the agent it goes back for', () async {
    fake.reply(
      'POST',
      '/api/external-agents/registry/rollback',
      const FakeReply(200),
    );

    await client.rollbackExternalAgent('goose');

    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/external-agents/registry/rollback');
    expect(jsonDecode(request.body), {'agent': 'goose'});
  });

  // The queue's routes (queue spec §7.1): the host's settings, the queue and
  // the backlog. Each path, method and decoded answer is pinned here, so a
  // model that joins them reads a route that cannot drift behind it.

  test('factoryHostSettings reads the settings and their ETag', () async {
    fake.reply(
      'GET',
      '/api/factory/host-settings',
      const FakeReply(
        200,
        headers: {'etag': '"settings-7"'},
        body:
            '{"settings":{"lanes":3},"slotLimit":8,"effective":3,'
            '"laneCeiling":4,"etag":"settings-7"}',
      ),
    );

    final state = await client.factoryHostSettings();

    expect(state.settings.lanes, 3);
    expect(state.slotLimit, 8);
    expect(state.effective, 3);
    expect(state.laneCeiling, 4);
    expect(state.eTag, 'settings-7');
    expect(fake.requests.single.method, 'GET');
    expect(fake.requests.single.uri, '/api/factory/host-settings');
  });

  test('putFactoryHostSettings names the ETag it read', () async {
    fake.reply(
      'PUT',
      '/api/factory/host-settings',
      const FakeReply(
        200,
        body:
            '{"settings":{"lanes":5},"slotLimit":16,"effective":5,'
            '"laneCeiling":8,"etag":"settings-8"}',
      ),
    );

    final state = await client.putFactoryHostSettings(
      const FactoryHostSettings(lanes: 5),
      '"settings-7"',
    );

    expect(state.settings.lanes, 5);
    expect(state.laneCeiling, 8);
    expect(state.eTag, 'settings-8');
    final request = fake.requests.single;
    expect(request.method, 'PUT');
    expect(request.uri, '/api/factory/host-settings');
    expect(request.headers['if-match'], '"settings-7"');
    expect(jsonDecode(request.body), {'lanes': 5});
  });

  test('factoryQueue decodes the lanes and each entry', () async {
    fake.reply(
      'GET',
      '/api/factory/queue',
      const FakeReply(
        200,
        body:
            '{"lanes":2,"held":1,"free":1,"paused":false,"next":['
            '{"itemId":"item-1","step":"resume_reviewer","started":true,'
            '"effectivePriority":"high"}],"items":['
            '{"itemId":"item-1","rank":"a0","lane":true},'
            '{"itemId":"item-2","rank":"a1","lane":false,"waiting":"need",'
            '"on":["item-1"]}]}',
      ),
    );

    final read = await client.factoryQueue();
    final queue = read.status;

    expect(read.nextKnown, isTrue);
    expect(queue.lanes, 2);
    expect(queue.held, 1);
    expect(queue.free, 1);
    expect(queue.next, hasLength(1));
    expect(queue.next.first.itemID, 'item-1');
    expect(queue.next.first.step, 'resume_reviewer');
    expect(queue.next.first.started, isTrue);
    expect(queue.next.first.effectivePriority, 'high');
    expect(queue.items, hasLength(2));
    final running = queue.items.first;
    expect(running.itemID, 'item-1');
    expect(running.rank, 'a0');
    expect(running.lane, isTrue);
    expect(running.waiting, isNull);
    final waiting = queue.items.last;
    expect(waiting.itemID, 'item-2');
    expect(waiting.lane, isFalse);
    expect(waiting.waiting, 'need');
    expect(waiting.on, ['item-1']);
    expect(fake.requests.single.method, 'GET');
    expect(fake.requests.single.uri, '/api/factory/queue');
  });

  test('an older bridge without next leaves the claim order unknown', () async {
    fake.reply(
      'GET',
      '/api/factory/queue',
      const FakeReply(
        200,
        body:
            '{"lanes":2,"held":1,"items":['
            '{"itemId":"item-1","rank":"a0","lane":true}]}',
      ),
    );

    final read = await client.factoryQueue();

    expect(read.nextKnown, isFalse);
    expect(read.status.next, isEmpty);
    expect(read.status.free, 1);
  });

  test(
    'factorySetPriority posts the request and reads the moved items',
    () async {
      fake.reply(
        'POST',
        '/api/factory/priority',
        FakeReply(
          200,
          body: jsonEncode({
            'items': [
              factoryItem(
                id: 'item-1',
                title: 'Fix the sign-in redirect',
                state: 'queued',
              ).toJson(),
            ],
          }),
        ),
      );

      final result = await client.factorySetPriority(
        const FactorySetPriorityRequest(
          requestID: 'priority-1',
          priority: 'high',
          reason: 'drop everything else',
          items: [FactorySetPriorityItem(id: 'item-1', expectedVersion: 3)],
        ),
      );

      expect(result.items, hasLength(1));
      expect(result.items.single.id, 'item-1');
      final request = fake.requests.single;
      expect(request.method, 'POST');
      expect(request.uri, '/api/factory/priority');
      expect(jsonDecode(request.body), {
        'requestId': 'priority-1',
        'priority': 'high',
        'reason': 'drop everything else',
        'items': [
          {'id': 'item-1', 'expectedVersion': 3},
        ],
      });
    },
  );

  test('factorySetPriority keeps a refusal\u2019s status and words', () async {
    fake.reply(
      'POST',
      '/api/factory/priority',
      const FakeReply(
        409,
        body:
            '{"error":"factory conflict","reason":"item item-2 inherits urgent '
            'priority from item-1"}',
      ),
    );

    await expectLater(
      client.factorySetPriority(
        const FactorySetPriorityRequest(
          requestID: 'priority-2',
          priority: 'low',
          items: [FactorySetPriorityItem(id: 'item-2', expectedVersion: 3)],
        ),
      ),
      throwsA(
        isA<BridgeFailure>()
            .having((failure) => failure.status, 'status', 409)
            .having(
              (failure) => failure.message,
              'words',
              contains('inherits urgent priority'),
            ),
      ),
    );
  });

  test('backlog reads one project\u2019s entries', () async {
    fake.reply(
      'GET',
      '/api/factory/backlog',
      FakeReply(
        200,
        body: jsonEncode({
          'entries': [_backlogJson(id: 'entry-1'), _backlogJson(id: 'entry-2')],
        }),
      ),
    );

    final entries = await client.backlog('/home/u/alpha');

    expect(entries.map((entry) => entry.id), ['entry-1', 'entry-2']);
    expect(entries.first.projectRoot, '/home/u/alpha');
    expect(entries.first.rank, 'a0');
    expect(entries.first.state, 'open');
    expect(entries.first.source.kind, 'person');
    final request = fake.requests.single;
    expect(request.method, 'GET');
    expect(request.uri, '/api/factory/backlog?project=%2Fhome%2Fu%2Falpha');
  });

  test('createBacklogEntry posts the entry and reads it', () async {
    fake.reply(
      'POST',
      '/api/factory/backlog',
      FakeReply(201, body: jsonEncode({'entry': _backlogJson(id: 'entry-3')})),
    );

    final entry = await client.createBacklogEntry(
      const BacklogEntryCreate(
        requestID: 'req-1',
        projectRoot: '/home/u/alpha',
        title: 'Tidy the docs',
      ),
    );

    expect(entry.id, 'entry-3');
    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/factory/backlog');
    final body = jsonDecode(request.body) as Map<String, dynamic>;
    expect(body['requestId'], 'req-1');
    expect(body['projectRoot'], '/home/u/alpha');
    expect(body['title'], 'Tidy the docs');
  });

  test('updateBacklogEntry puts one conditional edit', () async {
    fake.reply(
      'PUT',
      '/api/factory/backlog/entry-1',
      FakeReply(200, body: jsonEncode({'entry': _backlogJson(id: 'entry-1')})),
    );

    final entry = await client.updateBacklogEntry(
      'entry-1',
      const BacklogEntryUpdate(
        requestID: 'req-2',
        expectedVersion: 3,
        title: 'Tidy the docs, carefully',
      ),
    );

    expect(entry.id, 'entry-1');
    final request = fake.requests.single;
    expect(request.method, 'PUT');
    expect(request.uri, '/api/factory/backlog/entry-1');
    final body = jsonDecode(request.body) as Map<String, dynamic>;
    expect(body['requestId'], 'req-2');
    expect(body['expectedVersion'], 3);
    expect(body['title'], 'Tidy the docs, carefully');
    // A field the edit does not name is left out, so the bridge reads it as
    // unchanged rather than as a clear.
    expect(body.containsKey('notes'), isFalse);
  });

  test('deleteBacklogEntry names the request and the version', () async {
    fake.reply(
      'DELETE',
      '/api/factory/backlog/entry-1',
      FakeReply(200, body: jsonEncode({'entry': _backlogJson(id: 'entry-1')})),
    );

    await client.deleteBacklogEntry('entry-1', 'req-3', 4);

    final request = fake.requests.single;
    expect(request.method, 'DELETE');
    expect(request.uri, '/api/factory/backlog/entry-1');
    expect(jsonDecode(request.body), {
      'requestId': 'req-3',
      'expectedVersion': 4,
    });
  });

  test('startBacklogEntry answers the entry and its draft', () async {
    fake.reply(
      'POST',
      '/api/factory/backlog/entry-1/start',
      FakeReply(
        200,
        body: jsonEncode({
          'entry': _backlogJson(id: 'entry-1', state: 'started'),
          'draft': _draftJson(),
        }),
      ),
    );

    final started = await client.startBacklogEntry('entry-1', 'req-4', 2);

    expect(started.entry.state, 'started');
    expect(started.draft.id, 'draft-1');
    expect(started.draft.content.title, 'Tidy the docs');
    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/factory/backlog/entry-1/start');
    expect(jsonDecode(request.body), {
      'requestId': 'req-4',
      'expectedVersion': 2,
    });
  });

  test('startDrain names the instance and target under If-Match', () async {
    // The conditional request is the whole safety of the route: the revision
    // of the status the client displayed travels in If-Match, so a status it
    // has not seen is refused rather than acted on.
    fake.reply(
      'POST',
      '/api/daemon/update/start',
      const FakeReply(
        200,
        body:
            '{"drain":{"instanceId":"daemon-a","operationId":"op-1",'
            '"revision":5,"phase":"installing",'
            '"running":{"id":"pair-0","version":"1.2.2"},'
            '"target":{"id":"pair-1","version":"1.2.3"},'
            '"staged":{"id":"pair-1","version":"1.2.3"},'
            '"observedAt":1763300100000},"error":""}',
      ),
    );

    final reply = await client.startDrain('daemon-a', 'pair-1', 4);

    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/daemon/update/start');
    expect(request.headers['if-match'], '4');
    expect(jsonDecode(request.body), {
      'instanceId': 'daemon-a',
      'targetId': 'pair-1',
    });
    expect(reply.refused, isFalse);
    expect(reply.drain?.instanceID, 'daemon-a');
    expect(reply.drain?.operationID, 'op-1');
    expect(reply.drain?.revision, 5);
    expect(reply.drain?.phase, DrainPhase.drainPhaseInstalling);
    expect(reply.drain?.target?.id, 'pair-1');
  });

  test(
    'withdrawDrain names the instance and the drain, and no revision',
    () async {
      fake.reply(
        'POST',
        '/api/daemon/update/withdraw',
        const FakeReply(
          200,
          body:
              '{"drain":{"instanceId":"daemon-a","operationId":"op-1",'
              '"revision":6,"phase":"withdrawn","observedAt":1763300100000},'
              '"error":""}',
        ),
      );

      final reply = await client.withdrawDrain('daemon-a', 'op-1');

      final request = fake.requests.single;
      expect(request.method, 'POST');
      expect(request.uri, '/api/daemon/update/withdraw');
      expect(
        request.headers.containsKey('if-match'),
        isFalse,
        reason: 'a withdrawal names an operation, not a status',
      );
      expect(jsonDecode(request.body), {
        'instanceId': 'daemon-a',
        'drainId': 'op-1',
      });
      expect(reply.drain?.phase, DrainPhase.drainPhaseWithdrawn);
    },
  );

  test('a refused update keeps the daemon’s words and its status', () async {
    fake.reply(
      'POST',
      '/api/daemon/update/start',
      const FakeReply(
        412,
        body:
            '{"drain":{"instanceId":"daemon-a","revision":5,'
            '"phase":"target_changed","observedAt":1763300100000},'
            '"error":"the staged build changed"}',
      ),
    );

    await expectLater(
      client.startDrain('daemon-a', 'pair-1', 4),
      throwsA(
        isA<BridgeFailure>()
            .having((failure) => failure.status, 'status', 412)
            .having(
              (failure) => failure.message,
              'words',
              contains('the staged build changed'),
            ),
      ),
    );
    expect(fake.requests.single.headers['if-match'], '4');
  });

  test('a relayed host’s update keeps its route and its If-Match', () async {
    // A Studio in a browser reaches the host through the daemon that served
    // the page: the route is the host's, and the relay's prefix is added at
    // that one seam (one-daemon D10).
    fake.reply(
      'POST',
      '/api/hosts/box/api/daemon/update/start',
      const FakeReply(200, body: '{"error":""}'),
    );

    final relayed = BridgeClient(relayedTransport(transport, host: 'box'));
    final reply = await relayed.startDrain('daemon-box', 'pair-box', 11);

    final request = fake.requests.single;
    expect(request.uri, '/api/hosts/box/api/daemon/update/start');
    expect(request.headers['if-match'], '11');
    expect(jsonDecode(request.body), {
      'instanceId': 'daemon-box',
      'targetId': 'pair-box',
    });
    expect(reply.drain, isNull, reason: 'the host answered no status');
    expect(reply.refused, isFalse);
  });

  test('steerSubagent posts the request to the child’s route', () async {
    fake.reply(
      'POST',
      '/api/sessions/s-1/subagents/7/steer',
      const FakeReply(200, body: '{"requestId":"req-1","status":"accepted"}'),
    );

    final result = await client.steerSubagent(
      's-1',
      7,
      const SubagentSteerRequest(requestID: 'req-1', message: 'try the tests'),
    );

    expect(result.requestID, 'req-1');
    // An acceptance is all the bridge claims: the child may settle before it
    // reads the instruction.
    expect(result.status, 'accepted');
    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/sessions/s-1/subagents/7/steer');
    expect(jsonDecode(request.body), {
      'requestId': 'req-1',
      'message': 'try the tests',
    });
  });

  test('cancelSubagent posts to the child’s cancel route', () async {
    fake.reply(
      'POST',
      '/api/sessions/s-1/subagents/7/cancel',
      const FakeReply(200, body: '{"cancelled":true}'),
    );

    final result = await client.cancelSubagent('s-1', 7);

    expect(result.cancelled, isTrue);
    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/sessions/s-1/subagents/7/cancel');
  });

  test('overrideBudget posts to the agent’s override route', () async {
    fake.reply(
      'POST',
      '/api/agents/a-1/budget/override',
      const FakeReply(200, body: '{"status":"ok"}'),
    );

    await client.overrideBudget('a-1');

    final request = fake.requests.single;
    expect(request.method, 'POST');
    expect(request.uri, '/api/agents/a-1/budget/override');
  });

  test('deleteSession deletes by id', () async {
    fake.reply(
      'DELETE',
      '/api/sessions/s-1',
      const FakeReply(200, body: '{"status":"deleted"}'),
    );

    await client.deleteSession('s-1');

    final request = fake.requests.single;
    expect(request.method, 'DELETE');
    expect(request.uri, '/api/sessions/s-1');
  });

  test('a failed receipt probe is asked again, not remembered', () async {
    // A daemon that was restarting when it was asked is not a daemon without
    // receipts: latching the failure off would leave every later send without
    // its record for the life of the page.
    fake.replyOnce(
      'GET',
      '/api/daemon',
      const FakeReply(503, body: '{"error":"restarting"}'),
    );
    fake.reply(
      'GET',
      '/api/daemon',
      const FakeReply(
        200,
        body:
            '{"version":"0.9.1","profile":"local","pid":42,"startedAt":0,'
            '"socket":"/tmp/daemon.sock","projects":[],"pinned":[],'
            '"children":[],"hosts":[],"capabilities":["sendReceipts"]}',
      ),
    );

    expect(
      await client.recordsSends(),
      isFalse,
      reason: 'the probe failed, so nothing may be promised about this send',
    );
    expect(
      await client.recordsSends(),
      isTrue,
      reason: 'the failure was not an answer, so the next ask probes again',
    );
  });

  test('a send answered with non-JSON is a failure, not a delivery', () async {
    // A proxy's error page in front of a restarting daemon reads like this.
    // It proves nothing about the payload, so it must not be read as an
    // acceptance.
    fake.reply(
      'POST',
      '/api/sessions/s1/prompt',
      const FakeReply(200, body: '<html>bad gateway</html>'),
    );

    await expectLater(
      client.recordPrompt(
        's1',
        const PromptRequest(text: 'hello', requestID: 'req-1'),
      ),
      throwsA(
        isA<BridgeFailure>().having(
          (failure) => failure.message,
          'message',
          contains('not JSON'),
        ),
      ),
    );
  });

  test('a permission refusal carries its agent and projects', () async {
    fake.reply(
      'POST',
      '/api/threads/thread-1/resend',
      const FakeReply(
        403,
        body:
            '{"error":"Claude may not run in /home/u/alpha yet.",'
            '"code":"agent_not_allowed","agent":"Claude",'
            '"projects":["/home/u/alpha","/home/u/beta"]}',
      ),
    );

    await expectLater(
      client.resendThreadMessage(
        'thread-1',
        const ThreadResendRequest(requestID: 'talk-1'),
      ),
      throwsA(
        isA<BridgeFailure>()
            .having((failure) => failure.code, 'code', 'agent_not_allowed')
            .having((failure) => failure.agent, 'agent', 'Claude')
            .having((failure) => failure.projects, 'projects', [
              '/home/u/alpha',
              '/home/u/beta',
            ]),
      ),
    );
  });

  test('a stack read names what it holds', () async {
    const stack =
        '{"sessionId":"s-1","rev":1,"roots":["turn:1"],'
        '"nodes":[{"id":"turn:1","kind":"turn"}]}';
    fake.replyOnce(
      'GET',
      '/api/sessions/s-1/stack',
      const FakeReply(200, headers: {'etag': '"v1"'}, body: stack),
    );
    fake.replyOnce(
      'GET',
      '/api/sessions/s-1/stack',
      const FakeReply(304, headers: {'etag': '"v1"'}),
    );

    final first = await client.stackRead('s-1');
    expect(first.snapshot?.rev, 1);
    expect(first.etag, '"v1"');
    expect(fake.requests.last.headers['if-none-match'], isNull);
    expect(fake.requests.last.uri, '/api/sessions/s-1/stack');

    final second = await client.stackRead('s-1', etag: first.etag);
    expect(second.snapshot, isNull);
    expect(second.etag, '"v1"');
    expect(fake.requests.last.headers['if-none-match'], '"v1"');
  });

  test('a saved transcript read answers its state', () async {
    fake.reply(
      'GET',
      '/api/sessions/s-1/saved',
      const FakeReply(
        200,
        body:
            '{"sessionId":"s-1","state":"saved","stack":{"sessionId":"s-1",'
            '"rev":1,"roots":["turn:1"],"nodes":[{"id":"turn:1",'
            '"kind":"turn"}]}}',
      ),
    );

    final saved = await client.savedTranscript('s-1');

    expect(saved.state, 'saved');
    expect(saved.stack?.sessionID, 's-1');
    expect(fake.requests.single.uri, '/api/sessions/s-1/saved');
  });
}

/// One backlog entry as the bridge answers it: every field a screen reads, so
/// the decoder is exercised rather than a stub of it.
Map<String, dynamic> _backlogJson({
  required String id,
  String state = 'open',
}) => {
  'id': id,
  'projectRoot': '/home/u/alpha',
  'title': 'Tidy the docs',
  'notes': 'The readme first.',
  'tags': ['docs'],
  'links': [
    {'kind': 'url', 'ref': 'https://example.test/docs', 'title': 'Docs'},
  ],
  'rank': 'a0',
  'state': state,
  'source': {'kind': 'person'},
  'version': 1,
  'createdAt': '2026-11-17T04:00:00Z',
  'updatedAt': '2026-11-17T04:00:00Z',
};

/// One working draft as a start answers it.
Map<String, dynamic> _draftJson() => {
  'id': 'draft-1',
  'projectRoot': '/home/u/alpha',
  'version': 1,
  'state': 'editing',
  'content': {
    'title': 'Tidy the docs',
    'plan': 'The readme first.',
    'spec': '',
    'repoId': 'repo-1',
    'targetBranchOverride': '',
    'workspaceOverride': '',
    'implementerOverride': '',
    'reviewerOverride': '',
    'reviewerInstructions': '',
    'maxRoundsOverride': '',
    'ciPollOverride': '',
    'ciWaitOverride': '',
    'checksMode': '',
    'expectedChecksText': '',
    'native': true,
    'nativeChosen': true,
    'implementerAuto': true,
    'noRequiredCiAcknowledged': true,
    'backlogEntryId': 'entry-1',
  },
  'updatedAt': '2026-11-17T04:00:00Z',
};

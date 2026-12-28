import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/talk_start_model.dart';
import 'package:marshal_app/src/model/threads_model.dart';

import '../support/fake_bridge.dart';
import '../support/talk_screens.dart';
import 'support.dart';

String _list(List<Thread> threads, {WatchAsk? watch}) => jsonEncode({
  'threads': [for (final t in threads) t.toJson()],
  if (watch != null) 'watch': watch.toJson(),
});

Thread _asking() => Thread(
  id: 't-1',
  title: 'Export to CSV',
  projectIDs: const [],
  sessionID: 's-1',
  state: ThreadState.threadAsking,
  line: 'Which columns?',
  pending: const PendingRequest(
    kind: PendingKind.pendingApproval,
    id: 'tc-1',
    sessionID: 's-1',
  ),
  revision: 1,
  createdAt: '2026-11-17T04:00:00Z',
  activeAt: '2026-11-17T04:00:00Z',
);

Map<String, dynamic> _backlogEntry(
  String id,
  String state,
  String title,
  String source,
) => {
  'id': id,
  'projectRoot': '/home/u/marshal',
  'title': title,
  'rank': 'm',
  'state': state,
  'source': {'kind': source},
  'version': 1,
  'createdAt': '2026-11-17T04:00:00Z',
  'updatedAt': '2026-11-17T04:00:00Z',
};

void main() {
  test("a refused runner is said in the daemon's own words", () {
    final refusal = bridgeFailure(
      400,
      '{"error":"unsupported_runner","message":"Codex cannot plan yet."}',
    );

    expect(talkFailureWords(refusal), 'Codex cannot plan yet.');
  });

  Future<(ModelFixture, FakeBridge)> start(
    List<Thread> threads, {
    WatchAsk? watch,
  }) async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/marshal')]),
    ]);
    final bridge = fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/threads',
        FakeReply(200, body: _list(threads, watch: watch)),
      );
    await fixture.refresh();
    return (fixture, bridge);
  }

  Future<void> settle() =>
      Future<void>.delayed(const Duration(milliseconds: 200));

  int reads(FakeBridge bridge) => bridge.requests
      .where((r) => r.method == 'GET' && r.uri == '/api/threads')
      .length;

  test('a threads delta reads the list again', () async {
    final (fixture, bridge) = await start([]);
    final model = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(model.dispose);
    await settle();
    expect(reads(bridge), 1);

    fixture.delta('local', {'kind': 'threads'});
    await settle();
    expect(reads(bridge), 2);
  });

  test('a daemon with no threads route holds none', () async {
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ]);
    await fixture.refresh();
    final model = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(model.dispose);
    await settle();
    expect(model.failures, isEmpty);
    expect(model.entries, isEmpty);
    expect(model.loading, isFalse);
  });

  test('a thread asking is one ask under its session', () async {
    final (fixture, _) = await start([_asking()]);
    final threads = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(threads.dispose);
    final model = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      threads: threads,
    );
    addTearDown(model.dispose);
    await settle();
    expect(
      [for (final ask in model.asks) (ask.thread?.id, ask.thread?.talkId)],
      [('s-1', 't-1')],
    );
  });

  test('plans ready are one ask that opens the thread', () async {
    final (fixture, _) = await start([
      talkReadyThread(talkCard(ThreadReadyState.threadReadyOpen)),
    ]);
    final threads = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(threads.dispose);
    final model = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      threads: threads,
    );
    addTearDown(model.dispose);
    await settle();

    final ask = model.asks.single;
    expect(ask.kind, AskKind.plans);
    expect(ask.blocking, isTrue);
    expect(ask.title, '3 plans ready for you');
    expect(ask.thread?.talkId, 't-1');
    expect(
      [for (final action in ask.actions) (action.label, action.kind)],
      [('Review', AskActionKind.open)],
    );
  });

  WatchAsk makeWatch({
    String session = 'watch-session',
    String id = 'tc-watch',
    Map<String, Object?> params = const {
      'toolName': 'mcp.marshal-studio.factory_act',
      'reason': 'Retry *Example* with 2 more rounds',
    },
  }) => WatchAsk(
    sessionID: session,
    pending: PendingRequest(
      kind: PendingKind.pendingApproval,
      id: id,
      sessionID: session,
      params: params,
    ),
  );

  test('a request on Factory watch is one ask under its session', () async {
    final (fixture, _) = await start([], watch: makeWatch());
    final threads = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(threads.dispose);
    final model = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      threads: threads,
    );
    addTearDown(model.dispose);
    await settle();

    final ask = model.asks.single;
    expect(ask.title, 'Retry Example with 2 more rounds');
    expect(ask.body, isEmpty);
    expect(
      [for (final action in ask.actions) action.label],
      ['Approve once', 'Deny'],
    );
    expect(ask.thread?.title, 'Factory watch');
    expect(ask.thread?.id, 'watch-session');
    expect(ask.thread?.watch, isTrue);
    expect(ask.sessionId, 'watch-session');
    expect(ask.provenance, startsWith('Marshal › Factory watch'));
  });

  test('Factory watch\'s ask leaves when the list stops carrying it', () async {
    final (fixture, bridge) = await start([], watch: makeWatch());
    final threads = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(threads.dispose);
    final model = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      threads: threads,
    );
    addTearDown(model.dispose);
    await settle();
    expect(model.asks, hasLength(1));

    bridge.reply('GET', '/api/threads', FakeReply(200, body: _list([])));
    fixture.delta('local', {'kind': 'threads'});
    await settle();
    expect(model.asks, isEmpty);
  });

  test('a daemon that sends no watch gives no ask', () async {
    final (fixture, _) = await start([]);
    final threads = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(threads.dispose);
    final model = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      threads: threads,
    );
    addTearDown(model.dispose);
    await settle();
    expect(model.asks, isEmpty);
    expect(threads.watchAsk('local'), isNull);
  });

  test(
    'a tool approval that is not a factory confirmation keeps its words',
    () async {
      final shell = _asking();
      final thread = Thread(
        id: shell.id,
        title: shell.title,
        projectIDs: shell.projectIDs,
        sessionID: shell.sessionID,
        state: shell.state,
        line: shell.line,
        pending: const PendingRequest(
          kind: PendingKind.pendingApproval,
          id: 'tc-shell',
          sessionID: 's-1',
          params: {
            'toolName': 'shell.run',
            'command': 'go test ./...',
            'reason': 'Run the tests',
          },
        ),
        revision: shell.revision,
        createdAt: shell.createdAt,
        activeAt: shell.activeAt,
      );
      final (fixture, _) = await start([thread]);
      final threads = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
      addTearDown(threads.dispose);
      final model = InboxModel(
        fixture.store,
        client: fixture.clientFor,
        threads: threads,
      );
      addTearDown(model.dispose);
      await settle();

      final ask = model.asks.single;
      expect(ask.title, 'go test ./...');
      expect(ask.body, 'Run the tests');
    },
  );

  // A thread is made before its agent's session exists. The delta that says the
  // session is there can be read before the reply that made the thread arrives.
  test('a late reply does not take a new thread\'s session away', () async {
    final started = _asking();
    final made = Thread(
      id: started.id,
      title: started.title,
      projectIDs: const [],
      state: ThreadState.threadWorking,
      line: 'Working',
      revision: 0,
      createdAt: started.createdAt,
      activeAt: started.activeAt,
    );
    final (fixture, bridge) = await start([started]);
    bridge.reply(
      'POST',
      '/api/threads',
      FakeReply(201, body: jsonEncode(made.toJson())),
    );
    final model = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(model.dispose);
    await settle();
    final sessions = <String?>[];
    model.addListener(
      () => sessions.add(model.entry('local', 't-1')?.thread.sessionID),
    );

    await model.create(
      'local',
      const ThreadCreateRequest(message: PromptRequest(text: 'Export to CSV')),
    );
    expect(model.entry('local', 't-1')?.thread.sessionID, 's-1');
    await settle();
    expect(sessions, everyElement('s-1'));
  });

  test('a new thread is read again once it is made', () async {
    final (fixture, bridge) = await start([]);
    bridge.reply(
      'POST',
      '/api/threads',
      FakeReply(201, body: jsonEncode(_asking().toJson())),
    );
    final model = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(model.dispose);
    await settle();
    final before = reads(bridge);

    await model.create(
      'local',
      const ThreadCreateRequest(message: PromptRequest(text: 'Export to CSV')),
    );
    await settle();
    expect(reads(bridge), before + 1);
  });

  test('typing in a thread not started reaches no daemon', () async {
    final (fixture, bridge) = await start([]);
    final kept = <String, String>{};
    final desk = TalkDesk(
      store: fixture.store,
      clientFor: fixture.clientFor,
      readPreference: (key) => kept[key],
      writePreference: (key, value) => kept[key] = value,
    );
    addTearDown(desk.dispose);
    desk.blank;
    desk.draft.draft = 'half a thought';
    await settle();
    expect(bridge.requests.where((r) => r.method == 'POST'), isEmpty);

    final again = TalkDesk(
      store: fixture.store,
      clientFor: fixture.clientFor,
      readPreference: (key) => kept[key],
    );
    addTearDown(again.dispose);
    expect(again.draft.draft, 'half a thought');
  });

  test("a thread's unsent text outlives the desk", () async {
    final (fixture, _) = await start([]);
    final kept = <String, String>{};
    final desk = TalkDesk(
      store: fixture.store,
      clientFor: fixture.clientFor,
      readPreference: (key) => kept[key],
      writePreference: (key, value) => kept[key] = value,
    );
    addTearDown(desk.dispose);
    desk.viewFor('local', 't-1', 's-1').draft = 'half a thought';

    final again = TalkDesk(
      store: fixture.store,
      clientFor: fixture.clientFor,
      readPreference: (key) => kept[key],
      writePreference: (key, value) => kept[key] = value,
    );
    addTearDown(again.dispose);
    expect(again.viewFor('local', 't-1', 's-1').draft, 'half a thought');
  });

  test("a new session keeps the thread's unsent text", () async {
    final (fixture, _) = await start([]);
    final kept = <String, String>{};
    final desk = TalkDesk(
      store: fixture.store,
      clientFor: fixture.clientFor,
      readPreference: (key) => kept[key],
      writePreference: (key, value) => kept[key] = value,
    );
    addTearDown(desk.dispose);
    desk.viewFor('local', 't-1', 's-1').draft = 'half a thought';

    expect(desk.viewFor('local', 't-1', 's-2').draft, 'half a thought');
  });

  test(
    "an earlier session's send settling does not wipe the new session's text",
    () async {
      final thread = _asking();
      final (fixture, bridge) = await start([thread]);
      bridge.reply(
        'POST',
        '/api/threads/${thread.id}/messages',
        FakeReply(
          200,
          body: jsonEncode(thread.toJson()),
          delay: const Duration(milliseconds: 100),
        ),
      );
      final kept = <String, String>{};
      final desk = TalkDesk(
        store: fixture.store,
        clientFor: fixture.clientFor,
        readPreference: (key) => kept[key],
        writePreference: (key, value) => kept[key] = value,
      );
      addTearDown(desk.dispose);
      final old = desk.viewFor('local', thread.id, 's-1');
      final composer = desk.composerFor('local', thread, old);
      old.draft = 'hello';
      final sending = composer.send('hello');

      // The agent's session was lost and a new one began; the person is
      // already typing the next message.
      final fresh = desk.viewFor('local', thread.id, 's-2');
      fresh.draft = 'a new thought';
      expect(desk.drafts.of('local', thread.id), 'a new thought');

      await sending;
      await settle();

      expect(old.draft, isEmpty);
      expect(desk.drafts.of('local', thread.id), 'a new thought');
    },
  );

  test("an earlier session's send settling clears text the new session "
      'carried over untyped', () async {
    final thread = _asking();
    final (fixture, bridge) = await start([thread]);
    bridge.reply(
      'POST',
      '/api/threads/${thread.id}/messages',
      FakeReply(
        200,
        body: jsonEncode(thread.toJson()),
        delay: const Duration(milliseconds: 100),
      ),
    );
    final kept = <String, String>{};
    final desk = TalkDesk(
      store: fixture.store,
      clientFor: fixture.clientFor,
      readPreference: (key) => kept[key],
      writePreference: (key, value) => kept[key] = value,
    );
    addTearDown(desk.dispose);
    final old = desk.viewFor('local', thread.id, 's-1');
    final composer = desk.composerFor('local', thread, old);
    old.draft = 'hello';
    final sending = composer.send('hello');

    // The agent's session was lost and a new one began; the person has not
    // typed anything in it yet, so it carries the text that was on its way.
    final fresh = desk.viewFor('local', thread.id, 's-2');
    expect(fresh.draft, 'hello');

    await sending;
    await settle();

    expect(old.draft, isEmpty);
    expect(fresh.draft, isEmpty);
    expect(desk.drafts.of('local', thread.id), isEmpty);
  });

  test('sending again from a new box repeats the request ID', () async {
    final thread = _asking();
    final (fixture, bridge) = await start([thread]);
    bridge
      ..replyOnce(
        'POST',
        '/api/threads/${thread.id}/messages',
        const FakeReply(500, body: '{"error":"dropped"}'),
      )
      ..reply(
        'POST',
        '/api/threads/${thread.id}/messages',
        FakeReply(200, body: jsonEncode(thread.toJson())),
      );
    final desk = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(desk.dispose);
    final view = desk.viewFor('local', thread.id, 's-1');
    final first = desk.composerFor('local', thread, view);
    view.draft = 'hello';
    await first.send('hello');
    await settle();
    final failed = view.outgoing.single;
    expect(failed.failed, isTrue);
    first.dispose();

    final second = desk.composerFor('local', thread, view);
    await failed.again!();
    await settle();

    final posts = [
      for (final request in bridge.requests)
        if (request.method == 'POST' &&
            request.uri == '/api/threads/${thread.id}/messages')
          request,
    ];
    expect(posts, hasLength(2));
    final ids = [
      for (final request in posts)
        (jsonDecode(request.body) as Map<String, dynamic>)['requestId'],
    ];
    expect(ids.first, isNotEmpty);
    expect(ids.last, ids.first);
    second.dispose();
  });

  test(
    'a message accepted after its box closed clears the kept text',
    () async {
      final thread = _asking();
      final (fixture, bridge) = await start([thread]);
      bridge.reply(
        'POST',
        '/api/threads/${thread.id}/messages',
        FakeReply(
          200,
          body: jsonEncode(thread.toJson()),
          delay: const Duration(milliseconds: 100),
        ),
      );
      final kept = <String, String>{};
      final desk = TalkDesk(
        store: fixture.store,
        clientFor: fixture.clientFor,
        readPreference: (key) => kept[key],
        writePreference: (key, value) => kept[key] = value,
      );
      addTearDown(desk.dispose);
      final view = desk.viewFor('local', thread.id, 's-1');
      final composer = desk.composerFor('local', thread, view);
      view.draft = 'hello';
      expect(desk.drafts.of('local', thread.id), 'hello');

      final sending = composer.send('hello');
      composer.dispose();
      await sending;
      await settle();

      expect(desk.drafts.of('local', thread.id), isEmpty);
    },
  );

  test('the first message creates the thread and says so', () async {
    final (fixture, bridge) = await start([]);
    bridge.reply(
      'POST',
      '/api/threads',
      FakeReply(201, body: jsonEncode(_asking().toJson())),
    );
    final desk = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(desk.dispose);
    final started = <String>[];
    desk.onStarted = (host, thread) => started.add('$host/${thread.id}');
    final box = desk.blank;
    desk.draft.draft = 'Export to CSV';
    await box.send('Export to CSV');
    await settle();

    expect(started, ['local/t-1']);
    final post = bridge.requests.singleWhere((r) => r.method == 'POST');
    final body = jsonDecode(post.body) as Map<String, dynamic>;
    expect((body['message'] as Map)['text'], 'Export to CSV');
    expect((body['message'] as Map)['requestId'], isNotEmpty);
    expect(body['runner'], isNull);
  });

  const agents = ExternalAgents(
    agents: {
      'claude': ExternalAgent(command: 'claude', title: 'Claude', plans: true),
      'goose': ExternalAgent(
        command: 'goose',
        title: 'Goose',
        plans: false,
        plansProblem: 'Goose cannot be kept to planning.',
      ),
    },
    detected: [],
    projects: [],
    keyStore: '',
  );

  TalkStartModel chips(Map<String, String> kept) => TalkStartModel(
    places: const [TalkPlace(host: 'local', name: 'Any project')],
    routes: (_) => TalkRoutes(externalAgents: () async => agents),
    read: (key) => kept[key],
    write: (key, value) => kept[key] = value,
  );

  test('only an agent that can plan can run a thread', () async {
    final model = chips({});
    addTearDown(model.dispose);
    await model.load();
    expect(
      [for (final pick in model.runnerPicks) (pick.name, pick.enabled)],
      [('Marshal', true), ('Claude', true), ('Goose', false)],
    );
    expect(
      model.runnerPicks.last.explanation,
      'Goose cannot be kept to planning.',
    );
  });

  test('the last runner is remembered and sent', () async {
    final kept = <String, String>{};
    final first = chips(kept);
    addTearDown(first.dispose);
    await first.load();
    first.chooseRunner('claude');

    final next = chips(kept);
    addTearDown(next.dispose);
    await next.load();
    expect(next.runner, 'claude');
    expect(next.request(const PromptRequest(text: 'hi')).runner, 'claude');
  });

  TalkStartModel slots(
    ModelSlots models,
    Map<String, String> kept, {
    ProviderUsageAnswer? usage,
  }) => TalkStartModel(
    places: const [TalkPlace(host: 'local', name: 'Any project')],
    routes: (_) => TalkRoutes(
      models: () async => ModelsConfig(
        providers: const {},
        models: models,
        overrides: const {},
        discovered: const {},
        customAgents: const [],
        budgets: const Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      ),
      usage: usage == null ? null : () async => usage,
    ),
    read: (key) => kept[key],
    write: (key, value) => kept[key] = value,
  );

  ProviderUsageAnswer fullOllama({String? resetAt}) => ProviderUsageAnswer(
    providers: [
      ProviderUsage(
        provider: 'ollama',
        windows: [
          UsageWindow(label: 'week', used: 1, limited: true, resetAt: resetAt),
        ],
      ),
    ],
  );

  test('a new thread starts on the thread slot', () async {
    final model = slots(
      const ModelSlots(
        default_: 'local/small',
        marshal: 'local/large',
        thread: 'local/thread',
      ),
      {},
    );
    addTearDown(model.dispose);
    await model.load();
    expect(model.modelName, 'thread');
    expect(model.modelNote, isNull);
  });

  test('a full provider moves a new thread to the default model', () async {
    final model = slots(
      const ModelSlots(
        default_: 'deepseek/deepseek-chat',
        thread: 'ollama/qwen3-coder',
      ),
      {},
      usage: fullOllama(),
    );
    addTearDown(model.dispose);
    await model.load();
    expect(model.modelName, 'deepseek-chat');
    expect(
      model.modelNote,
      'Ollama is at its limit, so this thread starts on deepseek-chat.',
    );
  });

  test('the moved model is sent with the first message', () async {
    final model = slots(
      const ModelSlots(
        default_: 'deepseek/deepseek-chat',
        thread: 'ollama/qwen3-coder',
      ),
      {},
      usage: fullOllama(),
    );
    addTearDown(model.dispose);
    await model.load();
    final options = model.request(const PromptRequest(text: 'hi')).options;
    expect(options?['model'], 'deepseek/deepseek-chat');
  });

  test('a model the person chose stays, with a note', () async {
    final kept = <String, String>{};
    final model = slots(
      const ModelSlots(
        default_: 'deepseek/deepseek-chat',
        thread: 'ollama/qwen3-coder',
      ),
      kept,
      usage: fullOllama(
        resetAt: DateTime.now().add(const Duration(hours: 2)).toIso8601String(),
      ),
    );
    addTearDown(model.dispose);
    await model.load();
    model.chooseModel('ollama/qwen3-coder');
    expect(model.modelName, 'qwen3-coder');
    expect(model.modelNote, startsWith('Ollama is at its limit until '));
    expect(
      model.request(const PromptRequest(text: 'hi')).options?['model'],
      'ollama/qwen3-coder',
    );

    // A remembered choice is not replaced either, and its limit note is said
    // without a time when the reading has none.
    final remembered = slots(
      const ModelSlots(
        default_: 'deepseek/deepseek-chat',
        thread: 'ollama/qwen3-coder',
      ),
      kept,
      usage: fullOllama(),
    );
    addTearDown(remembered.dispose);
    await remembered.load();
    expect(remembered.modelName, 'qwen3-coder');
    expect(remembered.modelNote, 'Ollama is at its limit.');
  });

  test('both full keeps the first model', () async {
    final model = slots(
      const ModelSlots(
        default_: 'deepseek/deepseek-chat',
        thread: 'ollama/qwen3-coder',
      ),
      {},
      usage: ProviderUsageAnswer(
        providers: [
          ProviderUsage(
            provider: 'ollama',
            windows: const [UsageWindow(label: 'week', used: 1, limited: true)],
          ),
          ProviderUsage(
            provider: 'deepseek',
            windows: const [UsageWindow(label: 'week', used: 1, limited: true)],
          ),
        ],
      ),
    );
    addTearDown(model.dispose);
    await model.load();
    expect(model.modelName, 'qwen3-coder');
    expect(model.request(const PromptRequest(text: 'hi')).options, isNull);
    expect(model.modelNote, 'Ollama is at its limit.');
  });

  test('a reading that has reset is not a limit', () async {
    final reset = DateTime.now().subtract(const Duration(minutes: 1));
    final usage = fullOllama(resetAt: reset.toIso8601String());
    expect(providerAtLimit(usage, 'ollama', DateTime.now()), isFalse);
    expect(
      providerAtLimit(
        usage,
        'ollama',
        reset.subtract(const Duration(minutes: 1)),
      ),
      isTrue,
    );
    final model = slots(
      const ModelSlots(
        default_: 'deepseek/deepseek-chat',
        thread: 'ollama/qwen3-coder',
      ),
      {},
      usage: usage,
    );
    addTearDown(model.dispose);
    await model.load();
    expect(model.modelName, 'qwen3-coder');
    expect(model.modelNote, isNull);
  });

  test('the model chip starts at the Marshal slot', () async {
    final model = slots(
      const ModelSlots(default_: 'local/small', marshal: 'local/large'),
      {},
    );
    addTearDown(model.dispose);
    await model.load();
    expect(model.modelName, 'large');
  });

  test('with no Marshal slot the chip starts at the default', () async {
    final model = slots(const ModelSlots(default_: 'local/small'), {});
    addTearDown(model.dispose);
    await model.load();
    expect(model.modelName, 'small');
  });

  test('an untouched model chip sends no model', () async {
    final model = slots(
      const ModelSlots(default_: 'local/small', marshal: 'local/large'),
      {},
    );
    addTearDown(model.dispose);
    await model.load();
    final options = model.request(const PromptRequest(text: 'hi')).options;
    expect(options?['model'], isNull);
  });

  test('review notes and closed entries are not counted', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/marshal', mcpProjectID: 'proj-1')],
      ),
    ]);
    final bridge = fixture.bridges['local']!
      ..reply('GET', '/api/threads', FakeReply(200, body: _list(const [])))
      ..reply(
        'GET',
        '/api/factory/backlog',
        FakeReply(
          200,
          body: jsonEncode({
            'entries': [
              _backlogEntry('w-1', 'open', 'Written by a person', 'person'),
              _backlogEntry('n-1', 'open', 'A review note', 'factory'),
              _backlogEntry('w-2', 'dropped', 'A dropped entry', 'person'),
            ],
          }),
        ),
      );
    await fixture.refresh();
    final desk = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(desk.dispose);
    final model = desk.start(host: 'local', root: '/home/u/marshal');
    await model.load();
    await settle();

    expect(model.backlogCount, 1);
    expect(
      bridge.requests.where((r) => r.uri.contains('/api/factory/backlog')),
      isNotEmpty,
    );
  });

  test('a closed thread moves under Earlier after a week', () {
    expect(talkIsEarlier(talkThreads.last, talkNow), isTrue);
    expect(talkIsEarlier(talkThreads.first, talkNow), isFalse);
  });

  test('a thread has its own address', () {
    for (final place in [
      const Place.talk(),
      const Place.talk(host: 'local', id: 't-1'),
    ]) {
      expect(parsePlace(formatPlace(place)), place);
    }
  });
}

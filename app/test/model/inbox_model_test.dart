import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/threads_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show asksOf;
import 'package:marshal_app/src/model/thread_ref.dart' show ThreadKind;
import 'package:marshal_app/src/model/work_item_model.dart'
    show notConvergingHeadline;

import '../support/fake_bridge.dart';
import 'support.dart';

/// The Inbox's rules (F2 decision 7): every ask kind the fleet contract
/// carries, oldest first, answered through the bridge, kept when the answer
/// fails and gone only when the stream says so.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  PendingRequest approval({Map<String, Object?>? params}) => PendingRequest(
    kind: PendingKind.pendingApproval,
    id: 'tc-1',
    params: params ?? {'command': 'git push', 'reason': 'The branch is ready'},
  );

  PendingSubmission submission({String plan = ''}) => PendingSubmission(
    clientID: 'c-1',
    createdAt: now.subtract(const Duration(minutes: 30)).toIso8601String(),
    expiresAt: now.add(const Duration(hours: 1)).toIso8601String(),
    id: 's-1',
    mode: 'act',
    origin: 'tui',
    plan: plan,
    prompt: 'Fix the flaky test',
    ref: 'refs/heads/main',
    repoID: 'acme/widgets',
    title: 'Fix the flaky test',
  );

  InboxItem agentItem(String id, Duration age) => InboxItem(
    kind: InboxItemKind.inboxItemAgent,
    agentID: id,
    at: now.subtract(age).toIso8601String(),
  );

  /// One session row as the index reports one (P7 D7).
  SessionRow sessionRow({
    String id = 'sess_1',
    String? title = 'Fix the login bug',
    bool open = true,
    int? messageCount,
    PendingRequest? pending,
    Duration age = const Duration(minutes: 7),
  }) => SessionRow(
    sessionID: id,
    title: title,
    updatedAt: now.subtract(age).millisecondsSinceEpoch,
    messageCount: messageCount,
    open: open,
    viewers: 0,
    busy: false,
    pending: pending,
  );

  /// The index answer [fixture]'s host serves: one project's sessions.
  void serveSessions(
    ModelFixture fixture,
    List<SessionRow> sessions, {
    String? error,
  }) => fixture.serve('local', '/api/sessions/all', {
    'projects': [
      ProjectSessions(
        root: '/home/u/alpha',
        sessions: sessions,
        error: error,
      ).toJson(),
    ],
  });

  Future<InboxModel> inboxFor(ModelFixture fixture) async {
    await fixture.refresh();
    final model = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(model.dispose);
    return model;
  }

  /// The inbox with the factory's work items folded into its queue, so a
  /// fixture's factory asks are the same asks the app shows.
  Future<InboxModel> inboxWithFactory(ModelFixture fixture) async {
    await fixture.refresh();
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh();
    final model = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(model.dispose);
    return model;
  }

  test('answering a Factory watch request posts to its session', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    await fixture.refresh();
    final watch = WatchAsk(
      sessionID: 'watch-session',
      pending: PendingRequest(
        kind: PendingKind.pendingApproval,
        id: 'tc-watch',
        sessionID: 'watch-session',
        params: const {
          'toolName': 'mcp.marshal-studio.factory_act',
          'reason': 'Retry *Example* with 2 more rounds',
        },
      ),
    );
    fixture.bridges['local']!.reply(
      'GET',
      '/api/threads',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({'threads': <Object?>[], 'watch': watch.toJson()}),
      ),
    );
    fixture.servePost('local', '/api/permissions/tc-watch', {
      'status': 'resolved',
    });
    final threads = ThreadsModel.forFleet(fixture.store, fixture.clientFor);
    addTearDown(threads.dispose);
    await threads.reload();
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      threads: threads,
    );
    addTearDown(inbox.dispose);
    await Future<void>.delayed(const Duration(milliseconds: 20));

    final ask = inbox.asks.single;
    expect(ask.title, 'Retry Example with 2 more rounds');
    await inbox.answer(ask, ask.actions.first);
    expect(
      fixture.requests('local').last.uri,
      '/api/permissions/tc-watch?sessionId=watch-session',
    );
  });

  test('asks are oldest first', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-new',
            status: AgentState.agentAwaitingQuestion,
            pending: const PendingRequest(
              kind: PendingKind.pendingQuestion,
              id: 'q-new',
              params: {
                'questions': [
                  {'question': 'Which branch?'},
                ],
              },
            ),
            lastActive: now.subtract(const Duration(minutes: 2)),
          ),
          agent(
            id: 'a-old',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
            lastActive: now.subtract(const Duration(minutes: 40)),
          ),
        ],
        // The queue arrives in whatever order the bridge chose; the model is
        // what puts the oldest first.
        queue: [
          agentItem('a-new', const Duration(minutes: 2)),
          agentItem('a-old', const Duration(minutes: 40)),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);

    expect([for (final ask in inbox.asks) ask.id], ['tc-1', 'q-new']);
    expect(
      [for (final ask in inbox.asks) ask.kind],
      [AskKind.approval, AskKind.question],
    );
    expect(inbox.asks.first.since, now.subtract(const Duration(minutes: 40)));
  });

  test('an equivalent fleet refresh keeps asks and an updated answer value notifies', () async {
    AgentStatus waitingAgent(String value) => agent(
      id: 'a-1',
      status: AgentState.agentAwaitingQuestion,
      lastActive: now,
      pending: PendingRequest(
        kind: PendingKind.pendingQuestion,
        id: 'q-1',
        params: {
          'questions': [
            {
              'question': 'Which branch?',
              'options': [
                {'label': 'Stable', 'value': value},
              ],
            },
          ],
        },
      ),
    );
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', agents: [waitingAgent('main')]),
    ], now: now);
    final inbox = await inboxFor(fixture);
    final initial = inbox.asks;
    var changes = 0;
    inbox.addListener(() => changes++);

    await fixture.refresh();
    expect(inbox.asks, same(initial));
    expect(changes, 0);

    fixture.serve('local', '/api/agents', [waitingAgent('release').toJson()]);
    await fixture.refresh();
    expect(inbox.asks.single.questions.single.options.single.value, 'release');
    expect(changes, 1);
  });

  test('a parked request waits from when it was parked', () async {
    // A thread's own update moves on every delta and every access report, so
    // an ask measured from it can keep reading "waiting now"; the bridge's
    // own park time is what a person has actually been looking at.
    final parked = now.subtract(const Duration(minutes: 35));
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingQuestion,
            pending: PendingRequest(
              kind: PendingKind.pendingQuestion,
              id: 'q-1',
              params: {
                'questions': [
                  {'question': 'Which branch?'},
                ],
              },
              at: parked.millisecondsSinceEpoch,
            ),
            // Newer than the park time, as a status delta makes it.
            lastActive: now.subtract(const Duration(minutes: 2)),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);

    final ask = inbox.asks.single;
    expect(ask.since, parked);
    expect(ask.since.isUtc, isTrue);
  });

  test('a request with no park time waits from the agent', () async {
    // A bridge that did not see the request arrive records no park time, so
    // the agent's own last activity is the best its ask can say.
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
            lastActive: now.subtract(const Duration(minutes: 12)),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);

    expect(inbox.asks.single.since, now.subtract(const Duration(minutes: 12)));
  });

  test('approval actions', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-1',
      const FakeReply(200),
    );

    final ask = inbox.asks.single;
    expect(ask.kind, AskKind.approval);
    // An approval's title is the command; its body is why the agent asks.
    expect(ask.title, 'git push');
    expect(ask.body, 'The branch is ready');
    expect(ask.thread?.id, 'a-1');
    expect(
      [for (final action in ask.actions) action.label],
      ['Approve once', 'Deny'],
    );
    expect(ask.actions.first.primary, isTrue);
    expect(ask.actions.last.primary, isFalse);

    await inbox.answer(ask, ask.actions.first);

    final posted = fixture.requests('local').last;
    expect(posted.method, 'POST');
    expect(posted.uri, '/api/permissions/tc-1');
    expect(posted.body, '{"approved":true}');
    // Posted, and still shown: the stream has not confirmed it yet.
    expect(inbox.asks.single.state, AskState.sending);
  });

  group('a factory worker\'s ask', () {
    FactoryWorkerAsk workerAsk({
      PendingKind kind = PendingKind.pendingApproval,
      String requestID = 'tc-1',
      String agentID = 'a-1',
      String text = 'git push',
    }) => FactoryWorkerAsk(
      agentID: agentID,
      role: 'reviewer',
      kind: kind,
      requestID: requestID,
      text: text,
      since: now.subtract(const Duration(minutes: 9)).toIso8601String(),
    );

    test(
      'is the ask the fleet already reports, so it is answered as one',
      () async {
        final fixture = await ModelFixture.start([
          FixtureHost(
            name: 'local',
            projects: [project('/home/u/alpha')],
            agents: [
              agent(
                id: 'a-1',
                status: AgentState.agentAwaitingApproval,
                pending: approval(),
              ),
            ],
          ),
        ], now: now);
        final inbox = await inboxFor(fixture);
        fixture.bridges['local']!.reply(
          'POST',
          '/api/permissions/tc-1',
          const FakeReply(200),
        );

        final ask = inbox.workerAskFor('local', workerAsk(), sessionId: 's-1')!;

        expect(identical(ask, inbox.asks.single), isTrue);
        await inbox.answer(ask, ask.actions.first);
        expect(fixture.requests('local').last.uri, '/api/permissions/tc-1');
        expect(fixture.requests('local').last.body, '{"approved":true}');
      },
    );

    test(
      'is built from the queue\'s words when the fleet has not caught up',
      () async {
        final fixture = await ModelFixture.start([
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
        ], now: now);
        final inbox = await inboxFor(fixture);
        fixture.bridges['local']!.reply(
          'POST',
          '/api/permissions/tc-1',
          const FakeReply(200),
        );

        final ask = inbox.workerAskFor('local', workerAsk(), sessionId: 's-1')!;

        expect(inbox.asks, isEmpty);
        expect(ask.sessionId, 's-1');
        expect(ask.kind, AskKind.approval);
        expect(ask.title, 'git push');
        expect(ask.since, now.subtract(const Duration(minutes: 9)));
        expect(
          [for (final action in ask.actions) action.label],
          ['Approve once', 'Deny'],
        );
        await inbox.answer(ask, ask.actions.last);
        expect(
          fixture.requests('local').last.uri,
          '/api/permissions/tc-1?sessionId=s-1',
        );
        expect(fixture.requests('local').last.body, '{"approved":false}');
      },
    );

    test('is no ask without the worker\'s session, so nothing answers another '
        'agent\'s request with the same id', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
      ], now: now);
      final inbox = await inboxFor(fixture);

      expect(inbox.workerAskFor('local', workerAsk(), sessionId: ''), isNull);
    });

    test(
      'a question is answered with its text and the worker\'s words',
      () async {
        final fixture = await ModelFixture.start([
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
        ], now: now);
        final inbox = await inboxFor(fixture);
        fixture.bridges['local']!.reply(
          'POST',
          '/api/questions/q-7',
          const FakeReply(200),
        );

        final ask = inbox.workerAskFor(
          'local',
          workerAsk(
            kind: PendingKind.pendingQuestion,
            requestID: 'q-7',
            text: 'Which branch?',
          ),
          sessionId: 's-1',
        )!;
        expect(ask.kind, AskKind.question);
        expect(ask.actions.single.kind, AskActionKind.reply);

        await inbox.answer(ask, ask.actions.single, reply: ' release/next ');
        expect(
          fixture.requests('local').last.uri,
          '/api/questions/q-7?sessionId=s-1',
        );
        expect(
          fixture.requests('local').last.body,
          '{"answers":[{"question":"Which branch?","answer":"release/next"}]}',
        );
      },
    );

    test('a request another agent holds is not this worker\'s ask', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [
            agent(
              id: 'a-other',
              status: AgentState.agentAwaitingApproval,
              pending: approval(),
            ),
          ],
        ),
      ], now: now);
      final inbox = await inboxFor(fixture);

      final ask = inbox.workerAskFor(
        'local',
        workerAsk(agentID: 'a-1'),
        sessionId: 's-1',
      )!;

      expect(identical(ask, inbox.asks.single), isFalse);
      expect(ask.thread, isNull);
    });
  });

  // A tool call's id is unique only within its session: skill gates park
  // "skillgate-<skill>" and a model's calls start at call_0, so three parallel
  // reviewers can all wait on the same id. Each is its own ask, and its answer
  // names the session it came from.
  test(
    'two agents parked on the same id are two asks, answered by session',
    () async {
      PendingRequest parked(String session) => PendingRequest(
        kind: PendingKind.pendingApproval,
        id: 'skillgate-review',
        sessionID: session,
        params: const {'command': 'load skill', 'reason': 'The skill gate'},
      );
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [
            agent(
              id: 'a-1',
              status: AgentState.agentAwaitingApproval,
              pending: parked('sess_one'),
            ),
            agent(
              id: 'a-2',
              status: AgentState.agentAwaitingApproval,
              pending: parked('sess_two'),
            ),
          ],
        ),
      ], now: now);
      final inbox = await inboxFor(fixture);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/permissions/skillgate-review',
        const FakeReply(200),
      );

      expect(inbox.asks, hasLength(2));
      expect(
        {for (final ask in inbox.asks) ask.sessionId},
        {'sess_one', 'sess_two'},
      );
      expect({for (final ask in inbox.asks) ask.key}.length, 2);

      final second = inbox.asks.firstWhere(
        (ask) => ask.sessionId == 'sess_two',
      );
      await inbox.answer(second, second.actions.first);

      final posted = fixture.requests('local').last;
      expect(posted.method, 'POST');
      expect(
        posted.uri,
        '/api/permissions/skillgate-review?sessionId=sess_two',
      );
      // Only the one answered is marked sending; the other still waits.
      expect(
        inbox.asks.firstWhere((ask) => ask.sessionId == 'sess_one').state,
        AskState.waiting,
      );
    },
  );

  test('a question answer names the session that asked it', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingQuestion,
            pending: const PendingRequest(
              kind: PendingKind.pendingQuestion,
              id: 'call_0',
              sessionID: 'sess_one',
              params: {
                'questions': [
                  {
                    'question': 'Which branch?',
                    'options': [
                      {'label': 'main', 'value': 'main'},
                    ],
                  },
                ],
              },
            ),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/questions/call_0',
      const FakeReply(200),
    );

    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions.first);

    expect(
      fixture.requests('local').last.uri,
      '/api/questions/call_0?sessionId=sess_one',
    );
  });

  // The strix reviewers: a factory worker's agent parked ten hours on the
  // subagent model-cost consent. It is the fleet's own approval, so it is in
  // the needs-you list like any agent's and the same card answers it; there is
  // no second approval path for factory workers.
  test(
    'a factory worker parked on the model-cost consent is answerable',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [
            agent(
              id: 'factory-reviewer',
              status: AgentState.agentAwaitingApproval,
              pending: const PendingRequest(
                kind: PendingKind.pendingApproval,
                id: 'subagent-model-consent',
                params: {
                  'toolName': 'agent.run',
                  'risk': 'model-cost-consent',
                  'reason':
                      'Subagent will use glm-5.3-flash @ ollama-cloud '
                      '(different model/provider/cost than parent glm-5.4 @ '
                      'ollama-cloud). Approve?',
                },
              ),
              lastActive: now.subtract(const Duration(hours: 10)),
            ),
          ],
        ),
      ], now: now);
      final inbox = await inboxFor(fixture);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/permissions/subagent-model-consent',
        const FakeReply(200),
      );

      final ask = inbox.asks.single;
      expect(ask.kind, AskKind.approval);
      expect(ask.body, contains('Subagent will use glm-5.3-flash'));
      expect(
        [for (final action in ask.actions) action.label],
        ['Approve once', 'Deny'],
      );

      await inbox.answer(ask, ask.actions.first);
      final posted = fixture.requests('local').last;
      expect(posted.uri, '/api/permissions/subagent-model-consent');
      expect(posted.body, '{"approved":true}');
    },
  );

  test('deny posts a denial', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-1',
      const FakeReply(200),
    );

    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions[1]);

    final posted = fixture.requests('local').last;
    expect(posted.uri, '/api/permissions/tc-1');
    expect(posted.body, '{"approved":false}');
  });

  test('question actions', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingQuestion,
            pending: const PendingRequest(
              kind: PendingKind.pendingQuestion,
              id: 'q-1',
              params: {
                'questions': [
                  {
                    'question': 'Which branch?',
                    'options': [
                      {'label': 'main', 'value': 'main'},
                      {'label': 'next', 'value': 'release/next'},
                    ],
                  },
                ],
              },
            ),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/questions/q-1',
      const FakeReply(200),
    );

    final ask = inbox.asks.single;
    expect(ask.kind, AskKind.question);
    expect(ask.title, 'Which branch?');
    // Its own options, then a free reply.
    expect(
      [for (final action in ask.actions) action.label],
      ['main', 'next', 'Reply'],
    );
    // An option is not the primary one: the card draws them as equals.
    expect(ask.actions.first.primary, isFalse);

    // An option answers with its wire value, which need not be its label.
    await inbox.answer(ask, ask.actions[1]);
    expect(
      fixture.requests('local').last.body,
      '{"answers":[{"question":"Which branch?","answer":"release/next"}]}',
    );

    // A reply answers with the free text.
    await inbox.answer(ask, ask.actions.last, reply: '  a topic branch  ');
    expect(
      fixture.requests('local').last.body,
      '{"answers":[{"question":"Which branch?","answer":"a topic branch"}]}',
    );
  });

  test('a question lists what its options mean', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingQuestion,
            pending: const PendingRequest(
              kind: PendingKind.pendingQuestion,
              id: 'q-1',
              params: {
                'questions': [
                  {
                    'question': 'Which branch?',
                    'options': [
                      {
                        'label': 'main',
                        'value': 'main',
                        'description': '  Ship what is on the branch now  ',
                      },
                      {'label': 'next', 'value': 'release/next'},
                    ],
                  },
                ],
              },
            ),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);

    final ask = inbox.asks.single;
    final question = ask.questions.single;
    expect(
      [for (final option in question.options) option.description],
      ['Ship what is on the branch now', null],
    );
    // The option that was described says what choosing it means, in one line;
    // the one that was not adds no line of its own.
    expect(ask.body, 'main — Ship what is on the branch now');
  });

  test('a question’s options are equals', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingQuestion,
            pending: const PendingRequest(
              kind: PendingKind.pendingQuestion,
              id: 'q-1',
              params: {
                'questions': [
                  {
                    'question': 'Which branch?',
                    'options': [
                      {'label': 'main', 'value': 'main'},
                      {'label': 'next', 'value': 'release/next'},
                    ],
                  },
                ],
              },
            ),
          ),
        ],
      ),
    ], now: now);

    final inbox = await inboxFor(fixture);
    final ask = inbox.asks.single;
    expect(ask.kind, AskKind.question);
    expect(
      [for (final action in ask.actions) action.primary],
      [false, false, false],
      reason:
          'choosing among a question’s options is not the ask’s primary '
          'action, and neither is the free reply',
    );
  });

  /// Two questions in one request, which the agent answers as a pair: it
  /// requires exactly one Answer per Question, in order, and reads anything
  /// else as a decline (internal/acp/questions.go).
  Future<InboxModel> twoQuestions(ModelFixture fixture) async {
    fixture.serve('local', '/api/agents', [
      agent(
        id: 'a-1',
        status: AgentState.agentAwaitingQuestion,
        pending: const PendingRequest(
          kind: PendingKind.pendingQuestion,
          id: 'q-2',
          params: {
            'questions': [
              {
                'question': 'Which branch?',
                'options': [
                  {'label': 'main', 'value': 'main'},
                  {'label': 'next', 'value': 'release/next'},
                ],
              },
              {'question': 'When should it land?'},
            ],
          },
        ),
      ).toJson(),
    ]);
    await fixture.refresh();
    final model = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(model.dispose);
    return model;
  }

  test('a two-question ask posts one answer per question, in order', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    final inbox = await twoQuestions(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/questions/q-2',
      const FakeReply(200),
    );

    final ask = inbox.asks.single;
    expect(ask.questions, hasLength(2));
    expect(
      [for (final q in ask.questions) q.text],
      ['Which branch?', 'When should it land?'],
    );
    // One action commits both questions; a decline says so outright rather
    // than posting a shape the agent would read as one.
    expect(
      [for (final action in ask.actions) action.label],
      ['Answer', 'Decline'],
    );
    expect(ask.actions.first.primary, isTrue);
    expect(ask.body, '1 more question');

    await inbox.answer(ask, ask.actions.first, answers: ['main', 'Friday']);

    expect(
      fixture.requests('local').last.body,
      '{"answers":['
      '{"question":"Which branch?","answer":"main"},'
      '{"question":"When should it land?","answer":"Friday"}'
      ']}',
      reason: 'exactly one Answer per Question, in the request’s order',
    );
    expect(inbox.asks.single.state, AskState.sending);
  });

  test('a collected answer names the option’s wire value', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    final inbox = await twoQuestions(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/questions/q-2',
      const FakeReply(200),
    );

    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions.first, answers: ['next', 'Friday']);

    expect(
      fixture.requests('local').last.body,
      '{"answers":['
      '{"question":"Which branch?","answer":"release/next"},'
      '{"question":"When should it land?","answer":"Friday"}'
      ']}',
      reason:
          'the label a person reads is not always the value the agent reads',
    );
  });

  test(
    'a collected answer already naming a value is passed through whole',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
      ], now: now);
      fixture.serve('local', '/api/agents', [
        agent(
          id: 'a-1',
          status: AgentState.agentAwaitingQuestion,
          pending: const PendingRequest(
            kind: PendingKind.pendingQuestion,
            id: 'q-3',
            params: {
              'questions': [
                {
                  'question': 'How should it push?',
                  'multi': true,
                  'options': [
                    {'label': 'Clone, then push', 'value': 'clone,push'},
                  ],
                },
                {'question': 'When should it land?'},
              ],
            },
          ),
        ).toJson(),
      ]);
      await fixture.refresh();
      final inbox = InboxModel(fixture.store, client: fixture.clientFor);
      addTearDown(inbox.dispose);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/questions/q-3',
        const FakeReply(200),
      );

      final ask = inbox.asks.single;
      await inbox.answer(
        ask,
        ask.actions.first,
        answers: ['clone,push', 'Friday'],
      );

      expect(
        fixture.requests('local').last.body,
        '{"answers":['
        '{"question":"How should it push?","answer":"clone,push"},'
        '{"question":"When should it land?","answer":"Friday"}'
        ']}',
        reason: 'a value is sent whole, whatever a label or value contains',
      );
    },
  );

  test(
    'several answers keep commas in their values and typed words whole',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
      ], now: now);
      fixture.serve('local', '/api/agents', [
        agent(
          id: 'a-1',
          status: AgentState.agentAwaitingQuestion,
          pending: const PendingRequest(
            kind: PendingKind.pendingQuestion,
            id: 'q-4',
            params: {
              'questions': [
                {
                  'question': 'How should it push?',
                  'multi': true,
                  'options': [
                    {'label': 'Clone, then push', 'value': 'clone,push'},
                    {'label': 'Three', 'value': 'three'},
                  ],
                },
                {'question': 'When should it land?'},
              ],
            },
          ),
        ).toJson(),
      ]);
      await fixture.refresh();
      final inbox = InboxModel(fixture.store, client: fixture.clientFor);
      addTearDown(inbox.dispose);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/questions/q-4',
        const FakeReply(200),
      );

      final ask = inbox.asks.single;
      await inbox.answer(
        ask,
        ask.actions.first,
        answers: ['clone,push, three, a,b', 'Friday'],
      );

      expect(
        fixture.requests('local').last.body,
        '{"answers":['
        '{"question":"How should it push?",'
        '"answer":"clone,push, three, a,b"},'
        '{"question":"When should it land?","answer":"Friday"}'
        ']}',
        reason:
            'several answers arrive as values joined in order, then typed '
            'words: none of them may be split or respaced at a comma',
      );
    },
  );

  test('a collected answer that misses a question is not posted', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    final inbox = await twoQuestions(fixture);
    final before = fixture.requests('local').length;

    final ask = inbox.asks.single;
    // One answer for two questions, no answers at all, and a blank one: each
    // would be read as every question declined, so none is sent.
    await inbox.answer(ask, ask.actions.first, answers: ['main']);
    await inbox.answer(ask, ask.actions.first);
    await inbox.answer(ask, ask.actions.first, answers: ['main', '   ']);

    expect(fixture.requests('local'), hasLength(before));
    expect(inbox.asks.single.state, AskState.waiting);
  });

  test('declining a two-question ask says so outright', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    final inbox = await twoQuestions(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/questions/q-2',
      const FakeReply(200),
    );

    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions.last);

    expect(fixture.requests('local').last.body, '{"declined":true}');
  });

  test('a reply with no words is not sent', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingQuestion,
            pending: const PendingRequest(
              kind: PendingKind.pendingQuestion,
              id: 'q-1',
              params: {
                'questions': [
                  {'question': 'Which branch?'},
                ],
              },
            ),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    final before = fixture.requests('local').length;

    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions.single, reply: '   ');

    expect(fixture.requests('local'), hasLength(before));
    expect(inbox.asks.single.state, AskState.waiting);
  });

  test('intake actions', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemIntake,
            submission: submission(plan: '## Task 1\n\n### Task 2\n'),
            at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/pending/s-1/deny',
      const FakeReply(200, body: '{"status":"denied"}'),
    );

    final ask = inbox.asks.single;
    expect(ask.kind, AskKind.intake);
    expect(ask.title, 'Fix the flaky test');
    // A submission has no agent yet, so no thread.
    expect(ask.thread, isNull);
    // Its scale, so the operator can judge it before starting.
    expect(ask.body, 'acme/widgets · plan · 2 tasks');
    expect(
      [for (final action in ask.actions) action.label],
      ['Start', 'Decline'],
    );
    expect(ask.actions.first.primary, isTrue);

    await inbox.answer(ask, ask.actions.last);
    expect(fixture.requests('local').last.uri, '/api/pending/s-1/deny');
  });

  test('a failed answer keeps the ask', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-1',
      const FakeReply(500, body: '{"error":"the tool call is gone"}'),
    );

    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions.first);

    final failed = inbox.asks.single;
    expect(failed.state, AskState.failed);
    expect(failed.error, 'the tool call is gone');
    expect(
      [for (final action in failed.actions) action.label],
      ['Approve once', 'Deny'],
      reason: 'the same actions are how the answer is retried',
    );
  });

  test('an ask leaves when the stream confirms', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
          ),
        ],
        queue: [agentItem('a-1', const Duration(minutes: 5))],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-1',
      const FakeReply(200),
    );
    expect(inbox.asks, hasLength(1));

    await inbox.answer(inbox.asks.single, inbox.asks.single.actions.first);
    expect(inbox.asks, hasLength(1), reason: 'a sent answer is not done work');

    // The agent's request is answered: the snapshot no longer reports it, and
    // the bridge's queue is empty.
    fixture.serve('local', '/api/agents', [
      agent(id: 'a-1', status: AgentState.agentRunning).toJson(),
    ]);
    fixture.serve('local', '/api/inbox', {
      'groups': {
        'needsYou': [],
        'running': ['a-1'],
        'ready': [],
        'earlier': [],
      },
      'queue': <Object>[],
    });
    await fixture.refresh();

    expect(inbox.asks, isEmpty);
  });

  test('a successful answer decrements only after acknowledgement', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
          ),
        ],
        queue: [agentItem('a-1', const Duration(minutes: 5))],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-1',
      const FakeReply(200),
    );
    expect(inbox.asks, hasLength(1));

    // The post answered 200, but the stream has not stopped reporting the
    // ask: the count is not decremented, and the ask still says sending.
    await inbox.answer(inbox.asks.single, inbox.asks.single.actions.first);
    expect(inbox.asks, hasLength(1));
    expect(inbox.asks.single.state, AskState.sending);

    // The stream's receipt is the acknowledgement: only now does the count
    // drop, and the ask is gone.
    fixture.serve('local', '/api/agents', [
      agent(id: 'a-1', status: AgentState.agentRunning).toJson(),
    ]);
    fixture.serve('local', '/api/inbox', {
      'groups': {
        'needsYou': [],
        'running': ['a-1'],
        'ready': [],
        'earlier': [],
      },
      'queue': <Object>[],
    });
    await fixture.refresh();
    expect(inbox.asks, isEmpty);
  });

  test('a failed outcome becomes an ask', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemPull,
            pull: PullAsk(
              pull: 'acme/widgets#131',
              check: 'unit',
              outcome: 'forbidden_change',
              tried: 'it wanted to delete the failing test',
              finding: 'the test is right and the code is wrong',
              action: 'Fix it by hand, or ask a worker with a note',
              at: now.millisecondsSinceEpoch,
            ),
            at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
          ),
        ],
      ),
    ], now: now);

    final inbox = await inboxFor(fixture);
    final ask = inbox.asks.single;

    expect(ask.kind, AskKind.pull);
    expect(ask.title, '#131 · the fix was refused as a forbidden change');
    expect(ask.body, contains('unit'));
    expect(ask.body, contains('the test is right and the code is wrong'));
    expect(
      [for (final action in ask.actions) action.label],
      ['Open', 'Try again', 'Dismiss'],
    );
    expect(
      [for (final action in ask.actions) action.kind],
      [AskActionKind.open, AskActionKind.retry, AskActionKind.dismiss],
      reason: 'the first action is the primary one, and it comes first',
    );
    expect(ask.actions.first.primary, isTrue);
  });

  test('trying again asks a worker for the same check', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemPull,
            pull: PullAsk(
              pull: 'acme/widgets#131',
              check: 'unit',
              outcome: 'gave_up',
              at: now.millisecondsSinceEpoch,
            ),
            at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/pulls/${Uri.encodeComponent('acme/widgets#131')}/fix',
      const FakeReply(202, body: '{}'),
    );

    final ask = inbox.asks.single;
    final retry = ask.actions[1];
    await inbox.answer(ask, retry);

    final posted = fixture
        .requests('local')
        .where((r) => r.method == 'POST' && r.uri.contains('/fix'))
        .toList();
    expect(posted, hasLength(1));
    expect(posted.single.body, contains('"check":"unit"'));
  });

  test('a retry refused because a fix is already running waits, it does not '
      'fail', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemPull,
            pull: PullAsk(
              pull: 'acme/widgets#131',
              check: 'unit',
              outcome: 'gave_up',
              at: now.millisecondsSinceEpoch,
            ),
            at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/pulls/${Uri.encodeComponent('acme/widgets#131')}/fix',
      const FakeReply(409, body: '{"error":"a fix is already running"}'),
    );

    final before = fixture.requests('local').length;
    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions[1]);

    // A worker is already on the check: the same refusal the card's fix
    // control reads as "already running". The ask still waits, with no red
    // error — nothing about it failed.
    final after = inbox.asks.single;
    expect(after.state, AskState.waiting);
    expect(after.error, isNull);
    expect(
      [for (final action in after.actions) action.label],
      contains('Try again'),
      reason: 'the ask is answerable again, because it is still waiting',
    );

    // It reads what the bridge holds rather than reporting the refusal: the
    // running fix shows where the fleet reports it.
    expect(
      fixture
          .requests('local')
          .skip(before)
          .where(
            (request) =>
                request.method == 'GET' && request.uri.contains('/api/inbox'),
          ),
      isNotEmpty,
      reason: 'the record and the queue are read again after a 409',
    );
  });

  test(
    'a retry refused for any other reason keeps the bridge’s words',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          queue: [
            InboxItem(
              kind: InboxItemKind.inboxItemPull,
              pull: PullAsk(
                pull: 'acme/widgets#131',
                check: 'unit',
                outcome: 'gave_up',
                at: now.millisecondsSinceEpoch,
              ),
              at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
            ),
          ],
        ),
      ], now: now);
      final inbox = await inboxFor(fixture);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/pulls/${Uri.encodeComponent('acme/widgets#131')}/fix',
        const FakeReply(500, body: '{"error":"the bridge could not dispatch"}'),
      );

      final ask = inbox.asks.single;
      await inbox.answer(ask, ask.actions[1]);

      expect(inbox.asks.single.state, AskState.failed);
      expect(inbox.asks.single.error, isNotNull);
    },
  );

  test('dismissing a pull request ask closes it for the operator', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemPull,
            pull: PullAsk(
              pull: 'acme/widgets#131',
              check: 'unit',
              outcome: 'gave_up',
              at: now.millisecondsSinceEpoch,
            ),
            at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    final ask = inbox.asks.single;

    await inbox.answer(ask, ask.actions[2]);

    expect(inbox.asks, isEmpty, reason: 'the ask is closed here at once');
    // The dismissal is the operator's, not this window's: it is recorded on
    // the daemon so the next device to open finds the same ask gone, keyed by
    // the occurrence the person was shown (plan 3 task 2).
    final posted = fixture.requests('local').where((r) => r.method == 'PUT');
    expect(posted, hasLength(1));
    expect(posted.single.uri, '/api/operator/dismissals');
    expect(
      posted.single.body,
      contains(
        '"occurrence":"local|acme/widgets#131|${now.millisecondsSinceEpoch}"',
      ),
    );
    expect(posted.single.body, contains('"dismissed":true'));
  });

  test(
    'a dismissal recorded elsewhere hides the same occurrence here',
    () async {
      final pull = PullAsk(
        pull: 'acme/widgets#131',
        check: 'unit',
        outcome: 'gave_up',
        at: now.millisecondsSinceEpoch,
      );
      InboxItem item(DateTime at) => InboxItem(
        kind: InboxItemKind.inboxItemPull,
        pull: pull,
        at: at.toIso8601String(),
      );
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          queue: [item(now.subtract(const Duration(minutes: 5)))],
        ),
      ], now: now);
      final inbox = await inboxFor(fixture);
      expect(inbox.asks, hasLength(1));

      // Another device dismissed this exact occurrence. This one has dismissed
      // nothing, and adopts what the operator's record holds.
      inbox.adoptDismissals([
        'local|acme/widgets#131|${now.millisecondsSinceEpoch}',
      ]);
      expect(inbox.asks, isEmpty, reason: 'the dismissal follows the operator');
    },
  );

  test('a later occurrence of the same pull request stays visible', () async {
    final pull = PullAsk(
      pull: 'acme/widgets#131',
      check: 'unit',
      outcome: 'gave_up',
      at: now.millisecondsSinceEpoch,
    );
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemPull,
            pull: pull,
            at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);
    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions[2]);
    expect(inbox.asks, isEmpty);

    // The same pull request fails another check later: the bridge writes a new
    // ask at a new time, which is a new occurrence and is not dismissed.
    final later = now.add(const Duration(minutes: 30));
    fixture.serve('local', '/api/inbox', {
      'groups': const {
        'needsYou': <Object>[],
        'running': <Object>[],
        'ready': <Object>[],
        'earlier': <Object>[],
      },
      'queue': [
        InboxItem(
          kind: InboxItemKind.inboxItemPull,
          pull: PullAsk(
            pull: 'acme/widgets#131',
            check: 'lint',
            outcome: 'gave_up',
            at: later.millisecondsSinceEpoch,
          ),
          at: later.toIso8601String(),
        ).toJson(),
      ],
    });
    await fixture.refresh();

    expect(inbox.asks, hasLength(1), reason: 'a later occurrence waits again');
    expect(inbox.asks.single.body, contains('lint'));
  });

  test('every ask names its source, project and scope', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        agents: [
          agent(
            id: 'a-1',
            project: '/home/u/beta',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
          ),
        ],
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemIntake,
            submission: submission(),
            at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
          ),
        ],
        factoryItems: [
          factoryItem(id: 'item-1', state: 'draft', project: '/home/u/alpha'),
        ],
      ),
    ], now: now);
    final inbox = await inboxWithFactory(fixture);

    expect(inbox.asks, hasLength(3));

    final factoryAsk = inbox.asks.singleWhere(
      (ask) => ask.kind == AskKind.approvalDraft,
    );
    expect(factoryAsk.source, AskSource.factory);
    expect(factoryAsk.project, '/home/u/alpha');
    expect(factoryAsk.scope, AskScope.projectWide);

    final agentAsk = inbox.asks.singleWhere(
      (ask) => ask.kind == AskKind.approval,
    );
    expect(agentAsk.source, AskSource.fleet);
    expect(agentAsk.project, '/home/u/beta');
    expect(agentAsk.scope, AskScope.everyone);

    final intakeAsk = inbox.asks.singleWhere(
      (ask) => ask.kind == AskKind.intake,
    );
    expect(intakeAsk.source, AskSource.fleet);
    expect(intakeAsk.project, '');
    expect(intakeAsk.scope, AskScope.everyone);
  });

  test('a factory decision and the same worker\u2019s question stay separate '
      'asks', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        agents: [
          agent(
            id: 'agent-1',
            status: AgentState.agentAwaitingQuestion,
            pending: const PendingRequest(
              kind: PendingKind.pendingQuestion,
              id: 'q-1',
              params: {
                'questions': [
                  {'question': 'Which base should it use?'},
                ],
              },
            ),
          ),
        ],
        factoryItems: [
          factoryItem(
            id: 'item-1',
            workers: [factoryWorker(agentId: 'agent-1')],
            decision: FactoryDecision(
              id: 'd-1',
              kind: 'question',
              question: 'Should the worker rebase?',
              reason: 'The branch was cut from an old base.',
              effectID: 'effect-1',
              createdAt: now.toIso8601String(),
            ),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxWithFactory(fixture);

    final decision = inbox.asks.singleWhere(
      (ask) => ask.kind == AskKind.decision,
    );
    final question = inbox.asks.singleWhere(
      (ask) => ask.kind == AskKind.question,
    );

    expect(inbox.asks, hasLength(2));
    expect(decision.id, isNot(question.id));
    expect(decision.source, AskSource.factory);
    expect(question.source, AskSource.fleet);
    // Neither is folded away: the item's decision is not the worker's
    // question, and answering one must not drop the other.
    expect(inbox.asks, containsAll([decision, question]));
  });

  test('a source that names no project says so rather than guessing', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemIntake,
            submission: submission(),
            at: now.subtract(const Duration(minutes: 5)).toIso8601String(),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);

    final ask = inbox.asks.single;

    expect(ask.project, isEmpty);
    expect(ask.provenance, 'Fleet · Everyone');
    // No separator is left dangling where a project would have been.
    expect(ask.provenance.split(' · ').where((part) => part.isEmpty), isEmpty);
    expect(ask.provenance.contains('·  ·'), isFalse);
  });

  test('a thread’s ask leads with the thread', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/marshal')],
        agents: [
          agent(
            name: 'Reliable session recovery',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
            project: '/home/u/marshal',
            lastActive: now.subtract(const Duration(minutes: 3)),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxFor(fixture);

    final ask = inbox.asks.single;

    // The card names the thread that asked before the feed that reported it,
    // so one line says where the work is.
    expect(
      ask.provenance,
      'marshal › Reliable session recovery · Fleet · Everyone',
    );
    // The thread leads on its own: nothing is left blank where a part would
    // have been.
    expect(ask.provenance.split(' › '), hasLength(2));
    expect(ask.provenance.split(' · ').where((part) => part.isEmpty), isEmpty);
  });

  test('a draft blocks work, and a ready item is not listed at all', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [
          factoryItem(id: 'item-draft', state: 'draft'),
          factoryItem(id: 'item-ready', state: 'ready'),
        ],
      ),
    ], now: now);
    final inbox = await inboxWithFactory(fixture);

    final draft = inbox.asks.singleWhere(
      (ask) => ask.kind == AskKind.approvalDraft,
    );
    expect(draft.blocking, isTrue);
    // Its finish is under Ready to merge, not among what needs the person.
    expect(inbox.asks.where((ask) => ask.kind == AskKind.completion), isEmpty);
    // The item's own page still builds the ask, which blocks nothing.
    final completion = asksOf(
      'local',
      factoryItem(id: 'item-ready', state: 'ready'),
    ).single;
    expect(completion.blocking, isFalse);
  });

  test('factory asks are answered in their thread, not in the list', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
          ),
        ],
        factoryItems: [
          factoryItem(id: 'item-draft', state: 'draft'),
          factoryItem(
            id: 'item-decision',
            decision: FactoryDecision(
              id: 'd-1',
              kind: 'question',
              question: 'Should the worker rebase?',
              reason: 'The branch was cut from an old base.',
              effectID: 'effect-1',
              createdAt: now.toIso8601String(),
            ),
          ),
          factoryItem(id: 'item-recovery', state: 'needs_input'),
          factoryItem(id: 'item-ready', state: 'ready'),
        ],
      ),
    ], now: now);
    final inbox = await inboxWithFactory(fixture);

    for (final kind in const [
      AskKind.approvalDraft,
      AskKind.decision,
      AskKind.recovery,
    ]) {
      final ask = inbox.asks.singleWhere((ask) => ask.kind == kind);
      expect(ask.answeredInThread, isTrue, reason: kind.name);
    }

    final agentAsk = inbox.asks.singleWhere(
      (ask) => ask.kind == AskKind.approval,
    );
    expect(agentAsk.answeredInThread, isFalse);
  });

  test('inbox lists plan change under needs you', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-plan', state: 'implementing')],
        factoryStatuses: {
          'item-plan': FactoryItemStatus(
            itemID: 'item-plan',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: now.toIso8601String(),
            waitingSince: now
                .subtract(const Duration(minutes: 12))
                .toIso8601String(),
            pendingRevision: FactoryPendingPlanChange(
              id: 'rev-plan',
              version: 3,
              baseRevision: 1,
              baseHash: 'hash-1',
              candidateHash: 'candidate-rev-plan',
              createdBy: 'studio',
              createdAt: now
                  .subtract(const Duration(minutes: 12))
                  .toIso8601String(),
              status: 'proposed',
              assessmentState: 'unavailable',
            ),
          ),
        },
      ),
    ], now: now);
    final inbox = await inboxWithFactory(fixture);

    // The one ask its plan change raises is the person's, so the list shows
    // it: it blocks the work until they act.
    final ask = inbox.asks.single;
    expect(ask.kind, AskKind.planChange);
    expect(ask.blocking, isTrue);
    expect(ask.title, 'Plan change proposed');
    expect(ask.source, AskSource.factory);
    expect(inbox.asks.where((each) => each.blocking).length, 1);
  });

  test(
    'a stop on known findings names the decision and opens the item',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [
            factoryItem(
              id: 'item-stopped',
              state: 'stopped',
              decision: FactoryDecision(
                id: 'd-1',
                kind: 'not_converging',
                question: '',
                reason: 'the rounds stopped falling',
                effectID: 'effect-1',
                createdAt: now.toIso8601String(),
              ),
            ),
          ],
        ),
      ], now: now);
      final inbox = await inboxWithFactory(fixture);

      final ask = inbox.asks.single;

      // Where the stop appears, the decision is named in the words its thread
      // uses, and the card that holds the findings is one action away (C5).
      expect(ask.title, notConvergingHeadline);
      expect(ask.thread?.headline, notConvergingHeadline);
      expect(ask.actions, const [
        AskAction(
          'Open the work item',
          primary: true,
          kind: AskActionKind.open,
        ),
      ]);
      // Nothing accepts the findings inline: accepting needs them in view, and
      // the list has none of them.
      expect(
        ask.actions.where((action) => action.kind == AskActionKind.option),
        isEmpty,
      );
      expect(ask.answeredInThread, isTrue);

      // Opening it is the screen's: the list posts nothing.
      final before = fixture.requests('local').length;
      await inbox.answer(ask, ask.actions.single);
      expect(fixture.requests('local'), hasLength(before));
    },
  );

  test('every stop that raises known findings reads the same way', () async {
    // The bridge records every decision-stopped item as needs_input
    // (factory_controller.go), so a fixture that says 'stopped' would let a
    // fallback headline pass for the decision's own.
    const headlines = {
      'exhausted': 'The rounds are used up',
      'not_converging': notConvergingHeadline,
      'no_progress': 'Repairs stopped changing anything',
    };
    for (final MapEntry(key: kind, value: headline) in headlines.entries) {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [
            factoryItem(
              id: 'item-stopped',
              state: 'needs_input',
              decision: FactoryDecision(
                id: 'd-1',
                kind: kind,
                question: '',
                reason: 'the rounds stopped falling',
                effectID: 'effect-1',
                createdAt: now.toIso8601String(),
              ),
            ),
          ],
        ),
      ], now: now);
      final inbox = await inboxWithFactory(fixture);

      final ask = inbox.asks.single;

      expect(ask.title, headline, reason: kind);
      expect(ask.thread?.headline, headline, reason: kind);
      expect(ask.actions, hasLength(1), reason: kind);
      expect(ask.actions.single.kind, AskActionKind.open, reason: kind);
    }
  });

  test('a question decision still answers from the list', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [
          factoryItem(
            id: 'item-question',
            state: 'needs_input',
            decision: FactoryDecision(
              id: 'd-1',
              kind: 'question',
              question: 'Should the worker rebase?',
              reason: 'The branch was cut from an old base.',
              effectID: 'effect-1',
              createdAt: now.toIso8601String(),
            ),
          ),
        ],
      ),
    ], now: now);
    final inbox = await inboxWithFactory(fixture);

    final ask = inbox.asks.single;

    // A question is not a stop: it keeps the worker's own words and the one
    // answer it takes.
    expect(ask.title, 'Should the worker rebase?');
    expect(ask.actions, const [
      AskAction('Answer', primary: true, kind: AskActionKind.reply),
    ]);
  });

  test("a session's parked approval is an ask on its thread", () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    serveSessions(fixture, [sessionRow(pending: approval(), messageCount: 4)]);
    final inbox = await inboxFor(fixture);

    final ask = inbox.asks.single;
    expect(ask.kind, AskKind.approval);
    expect(ask.title, 'git push');
    // The ask sits on the session's own thread, not on an agent's (P7 D8),
    // and it is as old as the transcript's last activity.
    expect(ask.thread?.kind, ThreadKind.session);
    expect(ask.thread?.id, 'sess_1');
    expect(ask.thread?.project, '/home/u/alpha');
    expect(ask.project, '/home/u/alpha');
    expect(ask.since, now.subtract(const Duration(minutes: 7)));
  });

  test('answering it posts the permission', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    serveSessions(fixture, [sessionRow(pending: approval())]);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-1',
      const FakeReply(200),
    );

    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions.first);

    // An answer posts by the request's id, whatever thread asked.
    final posted = fixture.requests('local').last;
    expect(posted.method, 'POST');
    expect(posted.uri, '/api/permissions/tc-1');
    expect(posted.body, '{"approved":true}');
  });

  test('a session without pending asks nothing', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    serveSessions(fixture, [sessionRow(messageCount: 4)]);
    final inbox = await inboxFor(fixture);

    expect(inbox.asks, isEmpty);
  });

  /// One blocked request on [host], handed to the inbox as the Network
  /// section does, and an inbox that records which host an answer went to.
  Future<InboxModel> inboxWithBlock(
    ModelFixture fixture,
    List<String> answered,
  ) async {
    await fixture.refresh();
    final model = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      onAnswered: answered.add,
    );
    addTearDown(model.dispose);
    model.showPendingBlocks('local', const [
      NetPending(
        kind: 'network_block',
        sessionID: 's-1',
        agentID: 'a-1',
        host: 'api.example.com',
        workspace: 'default',
        at: 1763352000000,
      ),
    ]);
    return model;
  }

  test('answering a network ask asks for a re-read of its host', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    final answered = <String>[];
    final inbox = await inboxWithBlock(fixture, answered);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/network/decisions',
      const FakeReply(200, body: '{}'),
    );

    final ask = inbox.asks.single;
    expect(ask.kind, AskKind.network);
    await inbox.answer(ask, ask.actions.first);

    expect(answered, ['local']);
  });

  test('a failed answer asks for nothing', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    final answered = <String>[];
    final inbox = await inboxWithBlock(fixture, answered);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/network/decisions',
      const FakeReply(500, body: '{"error":"the host is gone"}'),
    );

    final ask = inbox.asks.single;
    await inbox.answer(ask, ask.actions.first);

    // Nothing changed on the bridge, so nothing is re-read.
    expect(answered, isEmpty);
    expect(inbox.asks.single.state, AskState.failed);
  });

  /// One occurrence as the ledger reports one (plan 5 task 3).
  Map<String, Object?> occurrence({
    String id = 'inst-1:approval:tc-1',
    String host = 'local',
    String ask = 'git push',
    bool resolved = false,
    int? resolvedAt,
    CoordinatorSourceState source =
        CoordinatorSourceState.coordinatorSourceFresh,
    String? sourceReason,
  }) => {
    'id': id,
    'ref': {'instanceId': 'inst-1', 'kind': 'approval', 'id': 'tc-1'},
    'host': host,
    'ask': ask,
    'url':
        'https://home.example/thread/$host/a-1?ask='
        '${Uri.encodeQueryComponent(id)}',
    'firstSeenAt': now.millisecondsSinceEpoch,
    'updatedAt': now.millisecondsSinceEpoch,
    if (resolved) 'resolved': true,
    'resolvedAt': ?resolvedAt,
    'source': source.wire,
    'sourceReason': ?sourceReason,
    'targets': const <Object?>[],
  };

  /// The route one occurrence is read by, as the fake bridge keys it: the
  /// client percent-encodes the occurrence and the bridge compares the path as
  /// it arrived.
  const occurrencePath =
      '/api/notifications/occurrences/inst-1%3Aapproval%3Atc-1';

  /// A fixture with one parked approval on this daemon.
  Future<ModelFixture> oneApproval() async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(
            id: 'a-1',
            status: AgentState.agentAwaitingApproval,
            pending: approval(),
          ),
        ],
      ),
    ], now: now);
    await fixture.refresh();
    return fixture;
  }

  /// One model over [fixture], disposed with the test.
  InboxModel inboxOver(ModelFixture fixture) {
    final model = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(model.dispose);
    return model;
  }

  test('a link parses the place a notification opens', () {
    final thread = AskLink.parse(
      Uri.parse(
        'https://home.example/thread/box/a-1?ask='
        '${Uri.encodeQueryComponent('inst-1:approval:tc-1')}',
      ),
    );
    expect(thread, isNotNull);
    expect(thread!.occurrence, 'inst-1:approval:tc-1');
    // The occurrence names the request, the kind and the owner — which is what
    // the card in this model is found by.
    expect(thread.requestID, 'tc-1');
    expect(thread.kind, 'approval');
    expect(thread.host, 'box');
    expect(thread.thread, 'a-1');

    final intake = AskLink.parse(
      Uri.parse('/inbox?ask=${Uri.encodeQueryComponent('inst-1:intake:s-1')}'),
    );
    expect(intake!.host, isNull);
    expect(intake.requestID, 's-1');
    expect(intake.thread, isNull);

    // A place that names no ask is not a link to one.
    expect(AskLink.parse(Uri.parse('/inbox')), isNull);
  });

  test(
    'opening a link rechecks the ask and marks it, answering nothing',
    () async {
      final fixture = await oneApproval();
      final inbox = inboxOver(fixture);
      fixture.serve('local', occurrencePath, occurrence());

      final link = AskLink.parse(
        Uri.parse(
          '/thread/local/a-1?ask='
          '${Uri.encodeQueryComponent('inst-1:approval:tc-1')}',
        ),
      );
      final receipt = await inbox.openLink(link!);

      expect(receipt.state, AskReceiptState.pending);
      expect(receipt.host, 'local');
      // The ask's own words, as the ledger recorded them, not a generic line.
      expect(receipt.ask, 'git push');
      // The card the link names is the one marked.
      expect(inbox.linkedAsk?.id, 'tc-1');
      expect(inbox.receipt, receipt);
      // Opening a notification never answers anything.
      expect(
        fixture.requests('local').where((r) => r.method == 'POST'),
        isEmpty,
      );
    },
  );

  test('an ask answered on the other device reads a receipt, not a second '
      'answer', () async {
    final fixture = await oneApproval();
    final phone = inboxOver(fixture);
    final laptop = inboxOver(fixture);
    fixture.serve('local', occurrencePath, occurrence());
    final link = AskLink.parse(
      Uri.parse(
        '/thread/local/a-1?ask='
        '${Uri.encodeQueryComponent('inst-1:approval:tc-1')}',
      ),
    );
    expect((await phone.openLink(link!)).state, AskReceiptState.pending);

    // The laptop answers it. Both devices post to the host that owns the ask,
    // so there is one settlement to reach.
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-1',
      const FakeReply(200),
    );
    await laptop.answer(laptop.asks.single, laptop.asks.single.actions.first);
    final answers = fixture
        .requests('local')
        .where((r) => r.method == 'POST' && r.uri.contains('/api/permissions'))
        .toList();
    expect(answers, hasLength(1), reason: 'one answer, one settlement');

    // The owning host stops reporting the ask, and the ledger says it was
    // answered.
    fixture.serve('local', '/api/agents', [agent(id: 'a-1').toJson()]);
    await fixture.refresh();
    expect(phone.asks, isEmpty);

    fixture.serve(
      'local',
      occurrencePath,
      occurrence(resolved: true, resolvedAt: now.millisecondsSinceEpoch),
    );
    final receipt = await phone.openLink(link);
    expect(receipt.state, AskReceiptState.resolved);
    expect(receipt.at, now);
    expect(receipt.ask, 'git push');
    // There is no card to answer: the decision is already settled.
    expect(phone.linkedAsk, isNull);
  });

  test(
    'a host that is not answering is labelled, never an all-clear',
    () async {
      final fixture = await oneApproval();
      final inbox = inboxOver(fixture);
      fixture.serve(
        'local',
        occurrencePath,
        occurrence(
          host: 'box',
          source: CoordinatorSourceState.coordinatorSourceUnavailable,
          sourceReason: 'box did not answer: connection refused',
        ),
      );

      final receipt = await inbox.openLink(
        AskLink(occurrence: 'inst-1:approval:tc-1', host: 'local'),
      );

      expect(receipt.state, AskReceiptState.stale);
      expect(receipt.reason, contains('did not answer'));
    },
  );

  test(
    'an occurrence the daemon no longer holds cannot be read here',
    () async {
      final fixture = await oneApproval();
      final inbox = inboxOver(fixture);
      // No route is served, so the daemon answers 404: the record has aged out.

      final receipt = await inbox.openLink(
        AskLink(occurrence: 'inst-1:approval:tc-1'),
      );

      expect(receipt.state, AskReceiptState.unknown);
      expect(receipt.reason, isNotEmpty);
      // The ask itself is still shown: what cannot be read is its outcome, not
      // the inbox.
      expect(inbox.asks, isNotEmpty);
    },
  );

  test('a paused agent needs you, and continuing overrides it', () async {
    BudgetReport budget({bool overridden = false}) => BudgetReport(
      budgets: const Budgets(
        dailyUSD: 10,
        perAgentUSD: 2,
        onDailyCap: 'pause',
        onAgentCap: 'pause',
      ),
      daily: const BudgetDaily(
        day: '2026-11-17',
        spentUSD: 2.4,
        blocked: false,
      ),
      agents: [
        BudgetAgentSpend(
          agentID: 'a-1',
          spentUSD: 2.4,
          paused: true,
          overridden: overridden,
        ),
      ],
      loaded: true,
    );
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [agent(id: 'a-1', name: 'Tidy the fixtures')],
        queue: const [],
        budget: budget(),
      ),
    ]);
    final inbox = await inboxFor(fixture);

    final ask = inbox.asks.singleWhere(
      (candidate) => candidate.kind == AskKind.budgetPaused,
    );
    expect(ask.title, 'Tidy the fixtures stopped at its budget');
    expect(ask.body, 'Spent \$2.40 of \$2.00 per agent.');
    expect(
      [for (final action in ask.actions) action.label],
      ['Continue past the budget'],
    );
    // It is not a block: nothing is waiting on the answer but the agent's own
    // next turn.
    expect(ask.blocking, isFalse);

    fixture.servePost('local', '/api/agents/a-1/budget/override', {
      'status': 'ok',
    });
    fixture.serve('local', '/api/budgets', budget(overridden: true).toJson());
    await inbox.answer(ask, ask.actions.single);
    await eventually(
      () => inbox.asks.every(
        (candidate) => candidate.kind != AskKind.budgetPaused,
      ),
      reason: 'an overridden agent is not paused any more',
    );
  });

  // A worker's request names the session it came from, and a request's id is
  // unique only within one: the card is built on the request's own session, a
  // question carries the options the agent framed, and an answer in flight
  // keeps its state across a status re-read (factory reliability finding 7).
  group("a worker's request", () {
    FactoryWorkerAsk request({
      String requestID = 'tc-1',
      String agentID = 'a-1',
      String? sessionID = 'sess-1',
      PendingKind kind = PendingKind.pendingApproval,
      String text = 'git push',
      List<FactoryWorkerAskQuestion>? questions,
    }) => FactoryWorkerAsk(
      agentID: agentID,
      role: 'reviewer',
      kind: kind,
      sessionID: sessionID,
      requestID: requestID,
      text: text,
      questions: questions,
      since: now.subtract(const Duration(minutes: 9)).toIso8601String(),
    );

    test('prefers the session the bridge reports to the worker record', () {
      final item = factoryItem(
        workers: [factoryWorker(agentId: 'a-1', sessionId: 'sess-record')],
      );

      expect(
        workerSessionOf(item, request(sessionID: 'sess-reported')),
        'sess-reported',
      );
      expect(workerSessionOf(item, request(sessionID: null)), 'sess-record');
    });

    test("answers on the request's own session, not the caller's", () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
      ], now: now);
      final inbox = await inboxFor(fixture);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/permissions/tc-1',
        const FakeReply(200),
      );

      final ask = inbox.workerAskFor(
        'local',
        request(sessionID: 'sess-reported'),
        sessionId: 'sess-record',
      )!;

      expect(ask.sessionId, 'sess-reported');
      await inbox.answer(ask, ask.actions.first);
      expect(
        fixture.requests('local').last.uri,
        '/api/permissions/tc-1?sessionId=sess-reported',
      );
    });

    test("a question carries the agent's own options", () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
      ], now: now);
      final inbox = await inboxFor(fixture);

      final ask = inbox.workerAskFor(
        'local',
        request(
          requestID: 'q-7',
          kind: PendingKind.pendingQuestion,
          text: 'Which branch?',
          questions: [
            FactoryWorkerAskQuestion(
              text: 'Which branch?',
              multi: true,
              options: const [
                FactoryWorkerAskOption(
                  label: 'release/next',
                  value: 'rel',
                  description: 'The release branch',
                ),
                FactoryWorkerAskOption(label: 'main', value: 'main'),
              ],
            ),
          ],
        ),
        sessionId: 'sess-1',
      )!;

      expect(ask.kind, AskKind.question);
      final question = ask.questions.single;
      expect(question.text, 'Which branch?');
      expect(question.multi, isTrue);
      expect(
        [
          for (final option in question.options)
            (option.label, option.value, option.description),
        ],
        [('release/next', 'rel', 'The release branch'), ('main', 'main', null)],
      );
    });

    test('keeps a failed answer across a status re-read', () async {
      final item = factoryItem(
        id: 'item-1',
        state: 'reviewing',
        workers: [
          factoryWorker(agentId: 'a-1', sessionId: 'sess-1', role: 'reviewer'),
        ],
      );
      final parked = request();
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [item],
          factoryStatuses: {
            'item-1': FactoryItemStatus(
              itemID: 'item-1',
              retryNeedsRounds: false,
              unpushed: 0,
              unpushedKnown: false,
              observedAt: now.toIso8601String(),
              waitingOn: 'person',
              waitingSince: now.toIso8601String(),
              asks: [parked],
            ),
          },
        ),
      ], now: now);
      final inbox = await inboxWithFactory(fixture);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/permissions/tc-1',
        const FakeReply(500, body: '{"error":"the daemon said no"}'),
      );

      final ask = inbox.workerAskFor('local', parked, sessionId: 'sess-1')!;
      await inbox.answer(ask, ask.actions.first);
      expect(
        inbox.workerAskFor('local', parked, sessionId: 'sess-1')!.state,
        AskState.failed,
      );

      // A notification re-reads the status, which still carries the request.
      // The failure must survive it: erased, the card would look untouched and
      // a second press would post a second answer.
      await fixture.refresh();
      expect(
        inbox.workerAskFor('local', parked, sessionId: 'sess-1')!.state,
        AskState.failed,
      );
    });
  });

  test('answerChoice waits for the question to be listed', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ], now: now);
    final inbox = await inboxFor(fixture);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/questions/q-1',
      const FakeReply(200),
    );
    final answered = inbox.answerChoice(
      'local',
      'q-1',
      'release',
      within: const Duration(seconds: 2),
    );
    await Future<void>.delayed(Duration.zero);
    fixture.serve('local', '/api/agents', [
      agent(
        id: 'a-1',
        status: AgentState.agentAwaitingQuestion,
        lastActive: now,
        pending: const PendingRequest(
          kind: PendingKind.pendingQuestion,
          id: 'q-1',
          params: {
            'questions': [
              {
                'question': 'Which branch?',
                'options': ['main', 'release'],
              },
            ],
          },
        ),
      ).toJson(),
    ]);
    await fixture.refresh();

    expect(await answered, isTrue);
    final posted = fixture.requests('local').last;
    expect(posted.method, 'POST');
    expect(posted.uri, '/api/questions/q-1');
    expect(posted.body, contains('"answer":"release"'));
  });

  test(
    'answerChoice refuses a label that is not a choice, and an approval',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [
            agent(
              id: 'a-1',
              status: AgentState.agentAwaitingQuestion,
              lastActive: now,
              pending: const PendingRequest(
                kind: PendingKind.pendingQuestion,
                id: 'q-1',
                params: {
                  'questions': [
                    {
                      'question': 'Which branch?',
                      'options': ['main', 'release'],
                    },
                  ],
                },
              ),
            ),
            agent(
              id: 'a-2',
              status: AgentState.agentAwaitingApproval,
              lastActive: now,
              pending: approval(),
            ),
          ],
        ),
      ], now: now);
      final inbox = await inboxFor(fixture);

      expect(await inbox.answerChoice('local', 'q-1', 'nope'), isFalse);
      expect(
        await inbox.answerChoice('local', 'tc-1', 'Approve once'),
        isFalse,
      );
      expect(
        fixture.requests('local').where((request) => request.method == 'POST'),
        isEmpty,
      );
    },
  );
}

/// The budget report one paused agent is read from.
BudgetReport budgetReportWith({required bool overridden}) => BudgetReport(
  budgets: const Budgets(
    dailyUSD: 10,
    perAgentUSD: 2,
    onDailyCap: 'pause',
    onAgentCap: 'pause',
  ),
  daily: const BudgetDaily(day: '2026-11-17', spentUSD: 2.4, blocked: false),
  agents: [
    BudgetAgentSpend(
      agentID: 'a-1',
      spentUSD: 2.4,
      paused: true,
      overridden: overridden,
    ),
  ],
  loaded: true,
);

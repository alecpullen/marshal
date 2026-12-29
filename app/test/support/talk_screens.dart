// ignore_for_file: prefer_initializing_formals

import 'dart:async';
import 'dart:convert';

import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart'
    show HostKind, HostReach, HostRegistry;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/talk_permission.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/threads_model.dart';
import 'package:marshal_app/src/model/watch_box_model.dart';
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart' show AnswerAsk;
import 'package:marshal_app/src/ui/kit/kit.dart' hide ThreadKind;
import 'package:marshal_app/src/ui/marshal/talk_list.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';

/// The threads with Marshal as the enforcement tests draw them: a host, two of
/// its projects and threads in several states.

final talkNow = DateTime.utc(2026, 11, 17, 4, 12);

Thread talkThread(
  String id,
  String title,
  ThreadState state,
  String line, {
  Duration age = const Duration(minutes: 2),
  String? session,
}) => Thread(
  id: id,
  title: title,
  projectIDs: const ['p-marshal'],
  state: state,
  line: line,
  sessionID: session,
  revision: 1,
  createdAt: talkNow.subtract(age).toIso8601String(),
  activeAt: talkNow.subtract(age).toIso8601String(),
);

/// Not const, so a picture can give one of them a request.
final talkThreads = [
  talkThread(
    't-1',
    'Export to CSV',
    ThreadState.threadAsking,
    'Which columns should it have?',
    session: 's-1',
  ),
  talkThread(
    't-2',
    'Sign-in redirect loops',
    ThreadState.threadWorking,
    'Reading the auth handlers',
    age: const Duration(minutes: 14),
  ),
  talkThread(
    't-3',
    'Faster search',
    ThreadState.threadIdle,
    'Waiting for you',
    age: const Duration(hours: 3),
  ),
  talkThread(
    't-4',
    'Nightly backup',
    ThreadState.threadFailed,
    'The model did not answer',
    age: const Duration(days: 1),
  ),
  talkThread(
    't-5',
    'Old plan for the importer',
    ThreadState.threadClosed,
    'Closed',
    age: const Duration(days: 20),
  ),
];

/// A fleet of one live host, read from nowhere.
class TalkFixtureStore extends FleetStore {
  TalkFixtureStore()
    : super(HostRegistry(discovery: () async => const []), now: () => talkNow);

  @override
  List<HostView> get hosts => [
    HostView(
      name: 'local',
      kind: HostKind.local,
      reach: HostReach.live,
      lastContact: talkNow,
    ),
  ];

  @override
  List<ProjectStatus> projects({String? host}) => const [
    ProjectStatus(
      root: '/home/u/marshal',
      available: true,
      trust: TrustState.trustTrusted,
      isolation: 'available',
      mcpProjectID: 'p-marshal',
    ),
  ];
}

/// A fleet of two live hosts, for the list's answers across hosts.
class TalkTwoHostStore extends TalkFixtureStore {
  @override
  List<HostView> get hosts => [
    HostView(
      name: 'local',
      kind: HostKind.local,
      reach: HostReach.live,
      lastContact: talkNow,
    ),
    HostView(
      name: 'other',
      kind: HostKind.local,
      reach: HostReach.live,
      lastContact: talkNow,
    ),
  ];
}

/// A list of threads on any host, as the answer tests draw them.
class TalkAnswerThreads extends ThreadsModel {
  TalkAnswerThreads(this.rows)
    : super(
        changes: ChangeNotifier(),
        hosts: () => const [],
        version: (_) => 0,
        clientFor: talkClient,
      );

  final List<TalkEntry> rows;

  @override
  List<TalkEntry> get entries => rows;

  @override
  bool get loading => false;

  @override
  Map<String, String> get failures => const {};
}

/// A desk whose resend is recorded, or refused in words.
class TalkAnswerDesk extends TalkDesk {
  TalkAnswerDesk({
    required List<TalkEntry> rows,
    this.resendWords,
    FleetStore? store,
  }) : super(
         store: store ?? TalkFixtureStore(),
         clientFor: talkClient,
         threads: TalkAnswerThreads(rows),
       );

  /// The refusal a resend throws, or null for a resend that is taken.
  final String? resendWords;
  int resends = 0;

  @override
  Future<void> resend(String host, String threadId) async {
    resends++;
    if (resendWords case final words?) throw TalkRefusal(words);
  }
}

/// A thread waiting on one question, its line the question itself.
Thread talkAskingThread({
  String id = 't-1',
  String title = 'Sign-in after a password change',
  String line = 'Should other devices be signed out too?',
  String session = 's-1',
  Duration age = const Duration(minutes: 6),
}) => talkThread(
  id,
  title,
  ThreadState.threadAsking,
  line,
  age: age,
  session: session,
);

/// A thread whose last message failed, with its words kept for Send again.
Thread talkListFailedThread({
  String id = 't-2',
  String title = 'Tidy the card names',
  String line = 'Your last message was not sent',
  String text = 'Use the names from the printed set.',
  Duration age = const Duration(minutes: 20),
}) => Thread(
  id: id,
  title: title,
  projectIDs: const ['p-marshal'],
  state: ThreadState.threadFailed,
  line: line,
  unsent: ThreadUnsent(text: text, attachments: 0),
  sessionID: 's-$id',
  revision: 1,
  createdAt: talkNow.subtract(age).toIso8601String(),
  activeAt: talkNow.subtract(age).toIso8601String(),
);

/// A thread whose plans wait on their card in the thread.
Thread talkListPlansThread({
  String id = 't-3',
  String title = 'Daily summary by email',
  String line = '2 plans ready for you',
  String session = 's-3',
  Duration age = const Duration(hours: 1),
}) => talkThread(
  id,
  title,
  ThreadState.threadPlansReady,
  line,
  age: age,
  session: session,
);

/// The threads the answer screens draw, one of each need.
List<Thread> talkAnswerThreads() => [
  talkAskingThread(),
  talkListFailedThread(),
  talkListPlansThread(),
  talkThread(
    't-4',
    'Export keeps the filters',
    ThreadState.threadWorking,
    'Reading how exports are built',
    age: const Duration(minutes: 2),
  ),
  talkThread(
    't-5',
    'Price history chart',
    ThreadState.threadIdle,
    '3 merged',
    age: const Duration(days: 1),
  ),
];

/// One question that a thread's row answers: yes or no in the ask's own
/// words, or an answer typed into the row.
inbox.Ask talkListQuestionAsk({
  String host = 'local',
  String id = 'q-1',
  String session = 's-1',
  String question = 'Should other devices be signed out too?',
  List<String> options = const [
    'Yes, all of them',
    'Only when the person asks for it',
  ],
  bool multi = false,
  inbox.AskState state = inbox.AskState.waiting,
  String? error,
  String title = 'Sign-in after a password change',
}) => inbox.Ask(
  host: host,
  id: id,
  sessionId: session,
  kind: inbox.AskKind.question,
  thread: ThreadRef(
    host: host,
    id: session,
    project: '',
    title: title,
    kind: ThreadKind.session,
    status: ThreadStatus.needsYou,
    headline: question,
    lastActive: talkNow,
    talkId: 't-1',
  ),
  title: question,
  body: '',
  actions: [
    for (final option in options) inbox.AskAction(option),
    const inbox.AskAction('Reply', kind: inbox.AskActionKind.reply),
  ],
  questions: [
    inbox.AskQuestion(
      text: question,
      multi: multi,
      options: [for (final option in options) inbox.AskOption(option)],
    ),
  ],
  since: talkNow.subtract(const Duration(minutes: 1)),
  source: AskSource.fleet,
  project: '',
  scope: AskScope.everyone,
  state: state,
  error: error,
);

/// A list that is already what a state draws.
class _FixtureThreads extends ThreadsModel {
  _FixtureThreads(this.state, this.threads, {this.ask})
    : super(
        changes: ChangeNotifier(),
        hosts: () => const [],
        version: (_) => 0,
        clientFor: talkClient,
      );

  final StateKind? state;
  final List<Thread> threads;

  /// What Factory watch waits for on this host, or null.
  final WatchAsk? ask;

  @override
  WatchAsk? watchAsk(String host) => host == 'local' ? ask : null;

  @override
  List<TalkEntry> get entries => switch (state) {
    StateKind.loading ||
    StateKind.empty ||
    StateKind.error ||
    StateKind.unavailable => const [],
    _ => [for (final thread in threads) (host: 'local', thread: thread)],
  };

  /// The threads asked for, in order; each is answered with the first one.
  final created = <ThreadCreateRequest>[];

  @override
  Future<Thread> create(String host, ThreadCreateRequest request) async {
    created.add(request);
    return threads.first;
  }

  @override
  bool get loading => state == StateKind.loading;

  @override
  Map<String, String> get failures => state == StateKind.error
      ? const {'local': 'The host could not be read.'}
      : const {};
}

/// A spec and three plans, as a thread's agent writes them.
final talkDocuments = [
  _document('d-spec', ThreadDocumentKind.threadSpec, 'Switching accounts', 0),
  _document('d-1', ThreadDocumentKind.threadPlan, 'Accounts', 1),
  _document('d-2', ThreadDocumentKind.threadPlan, 'Sign-in', 2, version: 2),
  _document('d-3', ThreadDocumentKind.threadPlan, 'Switcher', 3),
];

ThreadDocument _document(
  String id,
  ThreadDocumentKind kind,
  String title,
  int order, {
  int version = 1,
}) => ThreadDocument(
  id: id,
  kind: kind,
  title: title,
  order: order,
  version: version,
  bytes: 400,
  sha256: '$id-$version',
  savedAt: '2026-11-17T04:00:00Z',
);

/// Each document's words, by document and version.
const talkTexts = {
  'd-spec@1':
      '## Decisions\n\n'
      '- **Sign-in is per account.** Each keeps its own token in the '
      'keychain.\n'
      '- **One account is active at a time.** Sessions already running keep '
      'theirs.\n\n'
      '## Not in scope\n\n'
      'Sharing history between accounts.',
  'd-1@1':
      '## Steps\n\n1. Store each account under its own name.\n'
      '2. List them for the picker.',
  'd-2@1':
      '## Steps\n\n1. Ask which account to sign in.\n'
      '2. Keep the token for that account.',
  'd-2@2':
      '## Steps\n\n1. Ask which account to sign in.\n'
      '2. Keep the token for that account, and remember it was used last.\n\n'
      '```\ngo test ./internal/credentials\n```',
  'd-3@1': '## Steps\n\n1. A switcher in the account menu.',
};

const _config = FactoryConfig(
  repoID: 'r-marshal',
  projectRoot: '/home/u/marshal',
  hostID: 'local',
  targetBranch: 'main',
  workspace: '',
  native: true,
  implementerRouting: 'local/qwen3-coder',
  reviewerRouting: 'local/qwen3-coder',
  reviewerInstructions: '',
  implementerAuto: true,
  expectedChecks: [],
  noRequiredCIAcknowledged: true,
  maxRounds: 3,
  ciPollSeconds: 30,
  ciWaitSeconds: 600,
);

/// The card of the three plans, in [state].
ThreadReady talkCard(
  ThreadReadyState state, {
  ThreadReadyPress? press,
  String fingerprint = 'f-1',
  String id = 'card-1',
  List<String>? changed,
  FactoryOverviewCrew? crew,
}) {
  final pressed =
      state == ThreadReadyState.threadReadyPartial ||
      state == ThreadReadyState.threadReadyDone;
  final how = press ?? (pressed ? ThreadReadyPress.threadPressStart : null);
  final plans = [
    for (final (i, title) in const ['Accounts', 'Sign-in', 'Switcher'].indexed)
      ThreadReadyPlan(
        key: 'k$i',
        documentID: 'd-${i + 1}',
        version: i == 1 ? 2 : 1,
        sha256: 'd-${i + 1}',
        title: title,
        projectID: 'p-marshal',
        config: _config,
        crew: crew,
        needs: i == 0 ? null : ['key:k${i - 1}'],
        unchecked: i == 1 ? true : null,
        itemID:
            state == ThreadReadyState.threadReadyDone ||
                (state == ThreadReadyState.threadReadyPartial && i == 0)
            ? 'item-$i'
            : null,
        started:
            how == ThreadReadyPress.threadPressStart &&
                (state == ThreadReadyState.threadReadyDone ||
                    (state == ThreadReadyState.threadReadyPartial && i == 0))
            ? true
            : null,
        problem: state == ThreadReadyState.threadReadyPartial && i == 1
            ? 'The queue is full.'
            : null,
      ),
  ];
  return ThreadReady(
    id: id,
    state: state,
    title: 'Switching accounts',
    plans: plans,
    changed:
        changed ??
        (state == ThreadReadyState.threadReadyChanged ? ['d-2'] : null),
    fingerprint: fingerprint,
    press: how,
    createdAt: '2026-11-17T04:00:00Z',
  );
}

/// The thread whose plans are ready, with [card].
Thread talkReadyThread(
  ThreadReady? card, {
  ThreadState state = ThreadState.threadPlansReady,
}) => Thread(
  id: 't-1',
  title: 'Switching accounts',
  projectIDs: const ['p-marshal'],
  state: state,
  line: '3 plans ready for you',
  sessionID: 's-1',
  revision: 1,
  createdAt: '2026-11-17T04:00:00Z',
  activeAt: '2026-11-17T04:10:00Z',
  documents: 4,
  ready: card,
);

/// Usage where the thread slot's provider is at its limit and the default's is
/// not: a new thread starts on the default model and says why.
ProviderUsageAnswer talkLimitedUsage() => ProviderUsageAnswer(
  providers: [
    ProviderUsage(
      provider: 'ollama',
      windows: [
        UsageWindow(
          label: 'week',
          used: 1,
          limited: true,
          resetAt: DateTime.now()
              .add(const Duration(hours: 7))
              .toIso8601String(),
        ),
      ],
    ),
  ],
);

class TalkTransport implements Transport {
  TalkTransport({this.models, this.usage, this.backlog});

  /// Answers the backlog's routes, when a test brings its own.
  final Transport? backlog;

  final ModelSlots? models;
  final ProviderUsageAnswer? usage;

  @override
  Future<Response> send(Request request) async {
    final parts = request.path.split('/');
    if (backlog case final backlog?
        when request.path.startsWith('/api/factory/backlog')) {
      return backlog.send(request);
    }
    if (request.method == 'GET' &&
        parts.length >= 5 &&
        parts[4] == 'documents') {
      return _documents(request, parts);
    }
    final body = switch (request.path) {
      '/api/models' => jsonEncode(
        ModelsConfig(
          providers: const {
            'local': ProviderView(
              type: 'ollama',
              baseURL: 'http://127.0.0.1:11434',
              toolCalling: true,
              hasKey: false,
              keySource: 'none',
            ),
          },
          models: models ?? const ModelSlots(default_: 'local/qwen3-coder'),
          overrides: const {},
          discovered: const {},
          customAgents: const [],
          budgets: const Budgets(
            dailyUSD: 0,
            perAgentUSD: 0,
            onDailyCap: 'warn',
            onAgentCap: 'warn',
          ),
        ).toJson(),
      ),
      '/api/models/usage' => jsonEncode(
        (usage ?? const ProviderUsageAnswer(providers: [])).toJson(),
      ),
      '/api/recipes' => '[]',
      '/api/factory/backlog' => jsonEncode({
        'entries': [
          for (final (id, title, state) in const [
            ('b-1', 'Dark mode for reports', 'open'),
            ('b-2', 'Already being built', 'started'),
          ])
            BacklogEntry(
              id: id,
              projectRoot: '/home/u/marshal',
              title: title,
              rank: id,
              state: state,
              source: const BacklogSource(kind: 'person'),
              version: 1,
              createdAt: '2026-11-17T04:00:00Z',
              updatedAt: '2026-11-17T04:00:00Z',
            ).toJson(),
        ],
      }),
      _ => null,
    };
    return body == null
        ? const Response(status: 404, body: '{"error":"not_found"}')
        : Response(status: 200, body: body);
  }

  Response _documents(Request request, List<String> parts) {
    if (parts.length == 5) {
      return Response(
        status: 200,
        body: jsonEncode(ThreadDocuments(documents: talkDocuments).toJson()),
      );
    }
    final document = talkDocuments.firstWhere((d) => d.id == parts[5]);
    final version = request.query['version'] ?? '${document.version}';
    return Response(
      status: 200,
      body: jsonEncode(
        ThreadDocumentText(
          document: document,
          text: talkTexts['${document.id}@$version']!,
        ).toJson(),
      ),
    );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

BridgeClient talkClient(String host) => BridgeClient(TalkTransport());

/// The one Marshal conversation's task on the fixture host.
MarshalHome talkWatchHome({String session = 'coord-watch'}) => MarshalHome(
  task: CoordinatorTask(
    id: 'primary',
    sessionID: session,
    title: 'Marshal',
    status: CoordinatorTaskStatus.coordinatorTaskOpen,
    revision: 1,
    projects: const [],
    createdAt: talkNow
        .subtract(const Duration(days: 1))
        .toUtc()
        .toIso8601String(),
    updatedAt: talkNow
        .subtract(const Duration(minutes: 1))
        .toUtc()
        .toIso8601String(),
  ),
  agent: CoordinatorAgentState.coordinatorAgentRunning,
);

MarshalUpdate talkUpdate(String id, Duration age, String text) => MarshalUpdate(
  id: id,
  at: talkNow.subtract(age).toUtc().toIso8601String(),
  cause: 'changes',
  text: text,
);

WatchUpdateLine talkUpdateLine(Duration age, String text) =>
    (at: talkNow.subtract(age), text: text);

MarshalDecision talkDecision({
  String id = 'd-1',
  String question = 'Which of two items should go first?',
  String why =
      'Both change the same page, so the one that goes first sets the layout '
      'the other follows.',
  List<MarshalDecisionOption>? options,
}) => MarshalDecision(
  id: id,
  question: question,
  why: why,
  recommended: 'search',
  options:
      options ??
      const [
        MarshalDecisionOption(
          id: 'search',
          label: 'Search filters first',
          reply: 'Do the search filters first.',
        ),
        MarshalDecisionOption(
          id: 'order',
          label: 'Order page first',
          reply: 'Do the order page first.',
        ),
      ],
  basis: const [],
  status: MarshalDecisionStatus.marshalDecisionOpen,
  createdAt: talkNow
      .subtract(const Duration(minutes: 4))
      .toUtc()
      .toIso8601String(),
);

/// One open question as the box draws it.
MarshalDecisionView talkQuestion({
  String id = 'd-1',
  String question = 'Which of two items should go first?',
  String why =
      'Both change the same page, so the one that goes first sets the layout '
      'the other follows.',
  List<MarshalOptionView>? options,
  String? sending,
  String? refusal,
  String? blocked,
}) => MarshalDecisionView(
  id: id,
  question: question,
  why: why,
  options:
      options ??
      const [
        MarshalOptionView(
          id: 'search',
          label: 'Search filters first',
          recommended: true,
        ),
        MarshalOptionView(id: 'order', label: 'Order page first'),
      ],
  createdAt: talkNow.subtract(const Duration(minutes: 4)),
  sending: sending,
  refusal: refusal,
  blocked: blocked,
);

final talkWatchUpdates = [
  talkUpdateLine(
    const Duration(minutes: 4),
    'Search filters passed its review and is ready to merge.',
  ),
  talkUpdateLine(
    const Duration(minutes: 14),
    'Restarted a check that lost its connection. It passed.',
  ),
  talkUpdateLine(
    const Duration(minutes: 24),
    'Order page went back to its builder with two findings.',
  ),
];

MarshalWatch talkWatch({
  List<MarshalDecision>? decisions,
  List<MarshalUpdate>? updates,
  MarshalReply? reply,
  bool paused = false,
}) => MarshalWatch(
  commitments: const [],
  decisions: decisions ?? const [],
  actions: const [],
  watching: MarshalWatching(
    paused: paused,
    lastCheckAt: talkNow
        .subtract(const Duration(minutes: 2))
        .toUtc()
        .toIso8601String(),
    quietChecks: 0,
    held: 0,
    updates: updates ?? const [],
    reply: reply,
  ),
);

/// A watch model over the fixture host.
MarshalWatchModel talkWatchModel({
  MarshalWatch? watch,
  MarshalHome? home,
  Object? homeFailure,
  Object? watchFailure,
  MarshalCounts counts = (items: 13, running: 5, stopped: 0, queued: 8),
}) => MarshalWatchModel.seeded(
  host: 'local',
  now: () => talkNow,
  home: home ?? talkWatchHome(),
  watch: watch ?? talkWatch(),
  homeFailure: homeFailure,
  watchFailure: watchFailure,
  counts: counts,
);

/// A watch box fixture whose state a test can set and whose presses it
/// records.
class TalkWatchBox extends WatchBoxModel {
  TalkWatchBox({
    MarshalWatchModel? watch,
    bool open = false,
    MarshalDecisionView? question,
    List<WatchUpdateLine>? updates,
    String? sent,
    String? reply,
    bool sending = false,
    String? failure,
    String draft = '',
  }) : _open = open,
       _question = question,
       _updates = updates ?? const [],
       _sent = sent,
       _reply = reply,
       _sending = sending,
       _failure = failure,
       super(
         watch: watch ?? talkWatchModel(),
         prompt: (_, _) async {},
         steer: (_, _) async {},
       ) {
    this.draft = draft;
  }

  bool _open;
  MarshalDecisionView? _question;
  final List<WatchUpdateLine> _updates;
  String? _sent;
  String? _reply;
  bool _sending;
  String? _failure;

  /// The option ids answered, in order.
  final answers = <String>[];

  /// How many times a send was started.
  int sends = 0;

  @override
  bool get open => _open;

  @override
  void toggle() {
    _open = !_open;
    notifyListeners();
  }

  @override
  MarshalDecisionView? get question => _question;

  @override
  List<WatchUpdateLine> get updates => _updates;

  @override
  String? get sent => _sent;

  @override
  String? get reply => _reply;

  @override
  bool get sending => _sending;

  @override
  String? get failure => _failure;

  @override
  Future<void> answer(String optionId) async {
    answers.add(optionId);
  }

  @override
  Future<void> send() async {
    sends++;
  }

  void setQuestion(MarshalDecisionView? question) {
    _question = question;
    notifyListeners();
  }

  void setSending(bool sending) {
    _sending = sending;
    notifyListeners();
  }

  void setFailure(String? failure) {
    _failure = failure;
    notifyListeners();
  }

  void setSent(String? sent, {String? reply}) {
    _sent = sent;
    _reply = reply;
    notifyListeners();
  }
}

TalkDesk talkDesk({StateKind? state, List<Thread>? threads}) => TalkDesk(
  store: TalkFixtureStore(),
  clientFor: talkClient,
  threads: _FixtureThreads(state, threads ?? talkThreads),
);

/// A desk whose Factory watch box is [box], for the list's watch fixtures.
class TalkWatchDesk extends TalkDesk {
  TalkWatchDesk({
    required WatchBoxModel box,
    StateKind? state,
    List<Thread>? threads,
    WatchAsk? ask,
    Map<String, String>? preferences,
  }) : _box = box,
       super(
         store: TalkFixtureStore(),
         clientFor: talkClient,
         threads: _FixtureThreads(state, threads ?? talkThreads, ask: ask),
         readPreference: preferences == null ? null : (key) => preferences[key],
         writePreference: preferences == null
             ? null
             : (key, value) => preferences[key] = value,
       );

  final WatchBoxModel _box;

  @override
  WatchBoxModel watchBox(String host) => _box;
}

/// A desk whose thread pages open a seeded transcript, for the shell's own
/// Marshal screen fixtures.
TalkDesk talkFixtureDesk({StateKind? state}) => TalkFixtureDesk(
  store: TalkFixtureStore(),
  clientFor: talkClient,
  threads: _FixtureThreads(state, talkThreads),
);

/// The list beside a thread not started.
Widget talkListScreen({
  StateKind? state,
  bool watchOpen = false,
  bool answered = false,
  WatchAsk? ask,
  List<WatchUpdateLine>? updates,
  String draft = '',
  List<Thread>? threads,
  List<inbox.Ask> asks = const [],
  AnswerAsk? onAnswer,
  String? initialOpen,
}) {
  final box = TalkWatchBox(
    watch: talkWatchModel(
      watch: talkWatch(
        decisions: answered ? const [] : [talkDecision()],
        updates: [
          talkUpdate(
            'u-1',
            const Duration(minutes: 4),
            'Search filters passed its review and is ready to merge.',
          ),
          talkUpdate(
            'u-2',
            const Duration(minutes: 14),
            'Restarted a check that lost its connection. It passed.',
          ),
          talkUpdate(
            'u-3',
            const Duration(minutes: 24),
            'Order page went back to its builder with two findings.',
          ),
        ],
      ),
    ),
    open: watchOpen,
    question: answered ? null : talkQuestion(),
    updates: updates ?? talkWatchUpdates,
    sent: answered ? 'Search filters first' : null,
    reply: answered
        ? "Understood. I'll do that and tell you when it is done."
        : null,
    draft: draft,
  );
  final desk = TalkWatchDesk(
    box: box,
    state: state,
    ask: ask,
    threads: threads,
  );
  return SplitFrame(
    list: TalkList(
      desk: desk,
      place: state == null ? const Place.talk() : const Place.marshal(),
      now: talkNow,
      watchHost: 'local',
      watchedItems: 13,
      state: state,
      asks: asks,
      onAnswer: onAnswer,
      initialOpen: initialOpen,
      onOpen: (_) {},
    ),
    page: const SizedBox.shrink(),
  );
}

/// The text of each thread's first message [desk] asked for.
List<String> threadMessages(TalkDesk desk) => [
  for (final request in (desk.threads as _FixtureThreads).created)
    request.message.text,
];

/// A new thread over [backlog]'s entries and notes.
Widget newTalkScreenOver(Transport backlog, {TalkDesk? desk}) =>
    NewTalkPage(desk: desk ?? talkDeskOver(backlog), onOpen: (_) {});

TalkDesk talkDeskOver(
  Transport backlog, {
  void Function(String key, String value)? write,
  String? Function(String key)? read,
}) => TalkDesk(
  store: TalkFixtureStore(),
  clientFor: (_) => BridgeClient(TalkTransport(backlog: backlog)),
  threads: _FixtureThreads(null, talkThreads),
  readPreference: read,
  writePreference: write,
);

Widget newTalkScreen({
  StateKind? state,
  ModelSlots? models,
  ProviderUsageAnswer? usage,
}) {
  final desk = models == null && usage == null
      ? talkDesk(state: state)
      : TalkDesk(
          store: TalkFixtureStore(),
          clientFor: (_) =>
              BridgeClient(TalkTransport(models: models, usage: usage)),
          threads: _FixtureThreads(state, talkThreads),
        );
  return NewTalkPage(desk: desk, state: state);
}

/// A new thread's page while the thread its first message asked for is made.
Widget newTalkSendingScreen() {
  final desk = talkDesk();
  desk.draft
    ..draft = 'Export the report to CSV.'
    ..addOutgoing(
      Outgoing(
        text: 'Export the report to CSV.',
        steer: false,
        at: DateTime(2026, 1, 2, 9, 14),
      ),
    )
    ..holdDraft();
  return NewTalkPage(desk: desk);
}

const _transcript = StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1', 'msg:2']),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'I want to export the report to CSV.',
      ),
    ),
    WireNode(
      id: 'msg:2',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'assistant',
        content: 'I read the report code. One question before I write it up.',
      ),
    ),
  ],
);

Widget talkPageScreen({StateKind? state}) => TalkPage(
  desk: talkDesk(state: state),
  host: 'local',
  id: 't-1',
  state: state,
  now: talkNow,
  asks: const <inbox.Ask>[],
  storeFor: (_) => StackStore.seeded(_transcript),
  onOpen: (_) {},
);

/// A transcript whose last turn has work but no answer: what a thread shows
/// while its question waits on the person.
const talkWaitingTranscript = StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1', 'step:1']),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'I want to export the report to CSV.',
      ),
    ),
    WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(
        headline: 'Reading the report code',
        label: '2 reads',
        rest: 'Found the exporter and the columns it writes.',
        startedAt: 1000,
      ),
    ),
  ],
);

/// A turn a restart stopped, and a message still waiting for the next step.
const talkRestartedTranscript = StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(
      id: StackStore.bandId,
      kind: 'band',
      band: WireBand(done: 0, total: 0, waiting: ['Also check the phone']),
    ),
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'restart:1'],
    ),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'I want to export the report to CSV.',
      ),
    ),
    WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(
        headline: 'Writing the exporter',
        label: '2 reads',
        startedAt: 1000,
        endedAt: 2000,
      ),
    ),
    WireNode(
      id: 'restart:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'system',
        contentType: 'harness_notice',
        content: 'Restarting on a new build.',
      ),
    ),
  ],
);

/// A thread whose last turn a restart stopped, with a message still waiting.
Widget talkRestartScreen({StateKind? state}) => TalkPage(
  desk: talkDesk(state: state),
  host: 'local',
  id: 't-1',
  state: state,
  now: talkNow,
  asks: const <inbox.Ask>[],
  storeFor: (_) => StackStore.seeded(talkRestartedTranscript),
  onOpen: (_) {},
);

/// A thread's question with offered answers, one or [questions] of them.
inbox.Ask talkWaitingAsk(int questions) {
  const first = inbox.AskQuestion(
    text: 'Which columns should it have?',
    options: [
      inbox.AskOption(
        'Name and date',
        description: 'Only the two columns the report always shows.',
      ),
      inbox.AskOption(
        'All columns',
        description: 'Every column the report has, in its own order.',
      ),
      inbox.AskOption(
        'Only the totals',
        description: 'A short summary row for each account.',
      ),
    ],
  );
  const second = inbox.AskQuestion(
    text: 'Should it include a totals row?',
    options: [inbox.AskOption('Yes'), inbox.AskOption('No')],
  );
  final thread = talkThreads.first;
  return inbox.Ask(
    host: 'local',
    id: 'q-1',
    sessionId: 's-1',
    kind: inbox.AskKind.question,
    thread: talkRef('local', thread),
    title: first.text,
    body: '',
    actions: questions > 1
        ? const [
            inbox.AskAction(
              'Answer',
              primary: true,
              kind: inbox.AskActionKind.answer,
            ),
            inbox.AskAction('Decline', kind: inbox.AskActionKind.decline),
          ]
        : [
            for (final option in first.options) inbox.AskAction(option.label),
            const inbox.AskAction('Reply', kind: inbox.AskActionKind.reply),
          ],
    questions: questions > 1 ? [first, second] : [first],
    since: talkNow.subtract(const Duration(minutes: 1)),
    source: AskSource.fleet,
    project: '',
    scope: AskScope.everyone,
  );
}

/// A store whose first open never answers, so the thread is still opening.
StackStore talkOpeningStore() => StackStore(
  BridgeClient(TalkTransport()),
  's-1',
  fetcher: (_, _) => Completer<StackSnapshot>().future,
);

/// A store that shows a thread's saved messages while its session opens
/// (spec F2). With [failed] the open fails and the line says why, with Try
/// again (spec F3).
StackStore talkSavedStore({bool failed = false}) {
  final client = BridgeClient(TalkTransport());
  final opened = Completer<void>();
  return StackStore(
    client,
    's-1',
    events: () => client.sessionEvents('s-1'),
    saved: () async =>
        SavedTranscript(sessionID: 's-1', state: 'saved', stack: _transcript),
    opener: () async {
      if (failed) {
        throw BridgeFailure(
          403,
          '{"error":"This session belongs to someone else."}',
        );
      }
      await opened.future;
    },
    fetcher: (_, _) => Completer<StackSnapshot>().future,
  );
}

/// A store whose session cannot be opened, with the bridge's words. With
/// [recover], the next Try again opens it and reads [snapshot].
StackStore talkFailedStore({bool recover = false, StackSnapshot? snapshot}) {
  final client = BridgeClient(TalkTransport());
  var attempts = 0;
  return StackStore(
    client,
    's-1',
    events: () => client.sessionEvents('s-1'),
    opener: () async {
      attempts++;
      if (!recover || attempts == 1) {
        throw BridgeFailure(
          403,
          '{"error":"This session belongs to someone else."}',
        );
      }
    },
    fetcher: (_, _) async {
      if (!recover) {
        throw BridgeFailure(
          403,
          '{"error":"This session belongs to someone else."}',
        );
      }
      return snapshot ?? talkWaitingTranscript;
    },
  );
}

/// A store whose session was closed while idle: the bridge's 404 on a store
/// that has an opener (P7 decision 6).
StackStore talkGoneStore() {
  final client = BridgeClient(TalkTransport());
  return StackStore(
    client,
    's-1',
    events: () => client.sessionEvents('s-1'),
    opener: () async {},
    fetcher: (_, _) async {
      throw BridgeFailure(404, '{"error":"No session is open."}');
    },
  );
}

/// A store whose agent has no transcript for the session: the route's 501.
StackStore talkUnsupportedStore() {
  final client = BridgeClient(TalkTransport());
  return StackStore(
    client,
    's-1',
    events: () => client.sessionEvents('s-1'),
    opener: () async {},
    fetcher: (_, _) async {
      throw BridgeFailure(501, '{"error":"No stack for this session."}');
    },
  );
}

/// A thread that waits on one question, or on [questions] of them.
Widget talkWaitingScreen({int questions = 1, StateKind? state}) {
  final thread = talkThreads.first;
  return TalkPage(
    desk: talkDesk(state: state),
    host: 'local',
    id: thread.id,
    state: state,
    now: talkNow,
    asks: [talkWaitingAsk(questions)],
    storeFor: (_) => StackStore.seeded(talkWaitingTranscript),
    onOpen: (_) {},
  );
}

/// A thread whose transcript could not be opened.
Widget talkFailedScreen({StateKind? state}) => TalkPage(
  desk: talkDesk(state: state),
  host: 'local',
  id: 't-1',
  state: state,
  now: talkNow,
  asks: const <inbox.Ask>[],
  storeFor: (_) => talkFailedStore(),
  onOpen: (_) {},
);

/// A thread whose session was closed while idle.
Widget talkGoneScreen({StateKind? state}) => TalkPage(
  desk: talkDesk(state: state),
  host: 'local',
  id: 't-1',
  state: state,
  now: talkNow,
  asks: const <inbox.Ask>[],
  storeFor: (_) => talkGoneStore(),
  onOpen: (_) {},
);

/// A thread whose last message failed, with its message kept for Send again.
Thread talkUnsentThread({
  String reason = 'Claude Agent may not run here yet.',
  ThreadUnsent? unsent,
}) => Thread(
  id: 't-1',
  title: 'Export to CSV',
  projectIDs: const ['p-marshal'],
  runner: 'Claude Agent',
  state: ThreadState.threadFailed,
  line: reason,
  unsent:
      unsent ??
      const ThreadUnsent(
        text:
            'Export the report to CSV with the columns the report already '
            'has.',
        attachments: 2,
      ),
  sessionID: 's-1',
  revision: 1,
  createdAt: talkNow.subtract(const Duration(minutes: 2)).toIso8601String(),
  activeAt: talkNow.subtract(const Duration(minutes: 2)).toIso8601String(),
);

/// A thread whose last message failed, showing its reason, message and Send
/// again.
Widget talkFailedMessageScreen({StateKind? state}) {
  final thread = talkUnsentThread();
  return TalkPage(
    desk: talkDesk(state: state, threads: [thread, ...talkThreads.skip(1)]),
    host: 'local',
    id: thread.id,
    state: state,
    now: talkNow,
    asks: const <inbox.Ask>[],
    storeFor: (_) => StackStore.seeded(_transcript),
    onOpen: (_) {},
  );
}

/// A permission already asking, for the screen that draws the question.
class _AskingPermission extends TalkPermission {
  _AskingPermission(this._ask) : super((host, root) async {});

  final TalkPermissionAsk _ask;

  @override
  TalkPermissionAsk? get asking => _ask;

  @override
  bool get allowing => false;

  @override
  Future<T> guard<T>(String host, Future<T> Function() send) => send();

  @override
  Future<void> allow() async {}

  @override
  void decline() {}
}

class _AskingDesk extends TalkDesk {
  _AskingDesk({
    required super.store,
    required super.clientFor,
    required super.threads,
    required this.ask,
  });

  final TalkPermissionAsk ask;
  late final TalkPermission _permission = _AskingPermission(ask);

  @override
  TalkPermission permissionFor(String host, String threadId) => _permission;
}

/// An open thread asking to allow a project before a message is sent.
Widget talkPermissionScreen({StateKind? state}) {
  final thread = talkThread(
    't-1',
    'Export to CSV',
    ThreadState.threadIdle,
    'Waiting for you',
    session: 's-1',
  );
  final desk = _AskingDesk(
    store: TalkFixtureStore(),
    clientFor: talkClient,
    threads: _FixtureThreads(state, [thread, ...talkThreads.skip(1)]),
    ask: const (
      host: 'local',
      agent: 'Claude Agent',
      projects: ['/home/u/marshal'],
    ),
  );
  return TalkPage(
    desk: desk,
    host: 'local',
    id: thread.id,
    state: state,
    now: talkNow,
    asks: const <inbox.Ask>[],
    storeFor: (_) => StackStore.seeded(_transcript),
    onOpen: (_) {},
  );
}

/// A thread whose host answered with no transcript to read.
Widget talkNoTranscriptScreen({StateKind? state}) => TalkPage(
  desk: talkDesk(state: state),
  host: 'local',
  id: 't-1',
  state: state,
  now: talkNow,
  asks: const <inbox.Ask>[],
  storeFor: (_) => talkUnsupportedStore(),
  onOpen: (_) {},
);

/// A thread whose transcript is still opening.
Widget talkOpeningScreen({StateKind? state}) => TalkPage(
  desk: talkDesk(state: state),
  host: 'local',
  id: 't-1',
  state: state,
  now: talkNow,
  asks: const <inbox.Ask>[],
  storeFor: (_) => talkOpeningStore(),
  onOpen: (_) {},
);

/// A thread showing its saved messages while its session opens. With [failed]
/// the open failed and the line above the box says why (spec F2, F3).
Widget talkReconnectingScreen({StateKind? state, bool failed = false}) =>
    TalkPage(
      desk: talkDesk(state: state),
      host: 'local',
      id: 't-1',
      state: state,
      now: talkNow,
      asks: const <inbox.Ask>[],
      storeFor: (_) => talkSavedStore(failed: failed),
      onOpen: (_) {},
    );

String _saved(String id, int version) =>
    '{"document":{"id":"$id","version":$version}}';

/// A turn that read the code and wrote the documents, then the next one that
/// rewrote one.
final _planning = StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'msg:2'],
    ),
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'Also keep the last used account across restarts.',
      ),
    ),
    const WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      children: ['tool:1'],
      step: WireStep(headline: 'Saved the plans', startedAt: 0, endedAt: 40000),
    ),
    WireNode(
      id: 'tool:1',
      kind: 'tool',
      parent: 'step:1',
      tool: WireTool(
        name: 'thread_save_document',
        display: 'thread_save_document',
        calls: [
          WireCall(callID: 'c-1', output: _saved('d-spec', 1)),
          WireCall(callID: 'c-2', output: _saved('d-2', 2)),
        ],
      ),
    ),
    const WireNode(
      id: 'msg:2',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'assistant',
        content:
            'Done. Plan 2 now remembers the last account. I split the work '
            'in three so each can be merged on its own.',
      ),
    ),
  ],
);

/// A desk whose thread has its plans ready, reading a seeded transcript.
class TalkFixtureDesk extends TalkDesk {
  TalkFixtureDesk({
    required super.store,
    required super.clientFor,
    required super.threads,
    super.readPreference,
    super.writePreference,
  });

  @override
  StackStore storeFor(String host, String threadId, String sessionId) =>
      StackStore.seeded(_planning);
}

/// A desk whose thread composer records the words it sends.
class RecordingTalkDesk extends TalkDesk {
  RecordingTalkDesk(this.sent, {StateKind? state})
    : super(
        store: TalkFixtureStore(),
        clientFor: talkClient,
        threads: _FixtureThreads(state, talkThreads),
      );

  final List<String> sent;

  @override
  ComposerModel composerFor(String host, Thread thread, ThreadViewState view) =>
      ComposerModel(
        prompt: (text) async => sent.add(text),
        steer: (text) async => sent.add(text),
        cancel: () async {},
        setMode: (_) async {},
        access: () async => const AccessState(
          mode: 'act',
          auto: false,
          system: false,
          revision: 1,
        ),
        view: view,
      );
}

TalkDesk talkPlansDesk({
  StateKind? state,
  ThreadReady? card,
  Map<String, String>? preferences,
  FleetStore? store,
  BridgeClient Function(String host) clientFor = talkClient,
}) {
  final kept = preferences ?? <String, String>{};
  return TalkFixtureDesk(
    store: store ?? TalkFixtureStore(),
    clientFor: clientFor,
    threads: _FixtureThreads(state, [
      talkReadyThread(card ?? talkCard(ThreadReadyState.threadReadyOpen)),
      ...talkThreads.skip(1),
    ]),
    readPreference: (key) => kept[key],
    writePreference: (key, value) => kept[key] = value,
  );
}

/// A thread with documents and a card, as a phone or a wide window shows it.
Widget talkPlansScreen({
  StateKind? state,
  ThreadReady? card,
  bool documents = false,
  Map<String, String>? preferences,
}) => TalkPage(
  desk: talkPlansDesk(state: state, card: card, preferences: preferences),
  host: 'local',
  id: 't-1',
  state: state,
  documents: documents,
  now: talkNow,
  onOpen: (_) {},
);

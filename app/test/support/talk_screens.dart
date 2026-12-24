import 'dart:convert';

import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart'
    show HostKind, HostReach, HostRegistry;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/threads_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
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

/// A list that is already what a state draws.
class _FixtureThreads extends ThreadsModel {
  _FixtureThreads(this.state, this.threads)
    : super(
        changes: ChangeNotifier(),
        hosts: () => const [],
        version: (_) => 0,
        clientFor: _client,
      );

  final StateKind? state;
  final List<Thread> threads;

  @override
  List<TalkEntry> get entries => switch (state) {
    StateKind.loading ||
    StateKind.empty ||
    StateKind.error ||
    StateKind.unavailable => const [],
    _ => [for (final thread in threads) (host: 'local', thread: thread)],
  };

  @override
  bool get loading => state == StateKind.loading;

  @override
  Map<String, String> get failures => state == StateKind.error
      ? const {'local': 'The host could not be read.'}
      : const {};
}

class _Canned implements Transport {
  @override
  Future<Response> send(Request request) async {
    final body = switch (request.path) {
      '/api/models' => jsonEncode(
        const ModelsConfig(
          providers: {
            'local': ProviderView(
              type: 'ollama',
              baseURL: 'http://127.0.0.1:11434',
              toolCalling: true,
              hasKey: false,
              keySource: 'none',
            ),
          },
          models: ModelSlots(default_: 'local/qwen3-coder'),
          overrides: {},
          discovered: {},
          customAgents: [],
          budgets: Budgets(
            dailyUSD: 0,
            perAgentUSD: 0,
            onDailyCap: 'warn',
            onAgentCap: 'warn',
          ),
        ).toJson(),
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

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

BridgeClient _client(String host) => BridgeClient(_Canned());

TalkDesk talkDesk({StateKind? state, List<Thread>? threads}) => TalkDesk(
  store: TalkFixtureStore(),
  clientFor: _client,
  threads: _FixtureThreads(state, threads ?? talkThreads),
);

/// The list beside a thread not started.
Widget talkListScreen({StateKind? state}) {
  final desk = talkDesk(state: state);
  return SplitFrame(
    list: TalkList(
      desk: desk,
      place: state == null ? const Place.talk() : const Place.marshal(),
      now: talkNow,
      watchHost: 'local',
      watchedItems: 3,
      state: state,
      onOpen: (_) {},
    ),
    page: const SizedBox.shrink(),
  );
}

Widget newTalkScreen({StateKind? state}) => NewTalkPage(
  desk: talkDesk(state: state),
  state: state,
);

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

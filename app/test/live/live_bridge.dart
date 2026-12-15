import 'dart:convert';
import 'dart:io';

import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';

/// The bridge the live suite talks to, or null when this run was not started
/// by `TestStudioAgainstTheBridge` (`web/bridge/studio_live_test.go`).
///
/// Every live test file calls this and marks its tests `skip` when it is null,
/// so a plain `flutter test` passes without a bridge and the suite still runs
/// under the Go test that owns one.
LiveBridge? liveBridge() => _live;

final LiveBridge? _live = _open();

LiveBridge? _open() {
  const socket = String.fromEnvironment('MARSHAL_LIVE_SOCKET');
  const seedsPath = String.fromEnvironment('MARSHAL_LIVE_SEEDS');
  const ackPath = String.fromEnvironment('MARSHAL_LIVE_ACK');
  // No ack define is a plain `flutter test`: there is no bridge, and every
  // live test skips.
  if (ackPath.isEmpty) return null;
  // An ack define with no socket or seeds is a renamed --dart-define, and the
  // dangerous shape: every test would skip, `flutter test` would exit 0, and
  // the Go test that requires this suite would pass without running it. Fail
  // the load instead, so the run is red and says why.
  if (socket.isEmpty || seedsPath.isEmpty) {
    throw StateError(
      'the live bridge was started with MARSHAL_LIVE_ACK but no '
      'MARSHAL_LIVE_SOCKET/MARSHAL_LIVE_SEEDS: a renamed --dart-define must '
      'fail the suite, not skip it',
    );
  }
  final seedsFile = File(seedsPath);
  if (!seedsFile.existsSync()) {
    throw StateError('the live bridge seeds are missing: $seedsPath');
  }
  if (FileSystemEntity.typeSync(socket) == FileSystemEntityType.notFound) {
    throw StateError('the live bridge socket is missing: $socket');
  }
  // flutter_test's binding answers every HttpClient with 400; this bridge is a
  // real one on a unix socket, and the production transport is what the app
  // would use to reach it.
  HttpOverrides.global = null;
  final seeds =
      jsonDecode(seedsFile.readAsStringSync()) as Map<String, dynamic>;
  // The Go test that owns this bridge treats this file as the difference
  // between "the suite passed" and "the suite skipped everything".
  File(ackPath).writeAsStringSync('opened $socket\n');
  return LiveBridge(
    client: BridgeClient(unixTransport(socket)),
    transport: unixTransport(socket),
    seeds: seeds,
  );
}

/// One seeded bridge: the production client, and the ids the fixture created.
class LiveBridge {
  LiveBridge({
    required this.client,
    required this.transport,
    required this.seeds,
  });

  final BridgeClient client;

  /// The same production unix transport the client runs on, kept for the one
  /// route the client does not have: the fixture's own `/test/agent-calls`.
  final Transport transport;

  /// What the fixture seeded, as `studioSeeds` in
  /// `web/bridge/studio_live_test.go`.
  final Map<String, dynamic> seeds;

  /// The registered project's root, the project every live read is about.
  String get project => seeds['project'] as String;

  /// The repository the fixture registered, beside the harness's own.
  String get repo => seeds['repo'] as String;

  /// The PAT credential the fixture registered.
  String get credential => seeds['credential'] as String;

  /// The scripted agent the fixture spawned on the seeded project.
  String get agent => seeds['agent'] as String;

  /// The session id its routes answer to. The bridge resolves a session by
  /// agent id too, so this is the same value as [agent].
  String get session => seeds['session'] as String;

  /// A per-area id the area's own task seeded, or empty when it seeded none.
  String extra(String name) =>
      (seeds['extra'] as Map<String, dynamic>?)?[name] as String? ?? '';

  /// The factory draft the fixture created, so a factory read finds an item the
  /// bridge stored rather than one a test made up.
  String get factoryItem => seeds['factoryItem'] as String? ?? '';

  /// One read of the fixture's own `/test/agent-calls` route.
  Future<Map<String, dynamic>> _agentCallsPayload() async {
    final response = await transport.send(
      const Request(path: '/test/agent-calls'),
    );
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return jsonDecode(response.body) as Map<String, dynamic>;
  }

  /// What the scripted agent has received, in arrival order. Served by the
  /// fixture's own mux, never by the bridge a person reaches.
  Future<List<Map<String, dynamic>>> agentCalls({bool control = false}) async {
    final json = await _agentCallsPayload();
    // Two agents are scripted: the project child the fleet and the thread run
    // on (`calls`), and the control agent the daemon's config routes go to
    // (`control`).
    final key = control ? 'control' : 'calls';
    return [
      for (final call in (json[key] as List? ?? const []))
        (call as Map).cast<String, dynamic>(),
    ];
  }

  /// What each scripted agent was answered with for a request it issued
  /// itself — a parked permission or a parked question. The reply is the
  /// decision a person made, so a test can assert what the agent received
  /// rather than the status the bridge answered with.
  Future<List<Map<String, dynamic>>> agentAnswers({
    bool control = false,
  }) async {
    final json = await _agentCallsPayload();
    final key = control ? 'controlAnswers' : 'answers';
    return [
      for (final answer in (json[key] as List? ?? const []))
        (answer as Map).cast<String, dynamic>(),
    ];
  }

  /// Runs [attempt] while the bridge answers 410 Gone: the fixture injects the
  /// agent's request, and the bridge parks it asynchronously, so a decision
  /// must not race the parking.
  Future<T> waitForParked<T>(
    Future<T> Function() attempt, {
    Duration timeout = const Duration(seconds: 5),
  }) async {
    final deadline = DateTime.now().add(timeout);
    while (true) {
      try {
        return await attempt();
      } on BridgeFailure catch (failure) {
        if (failure.status != 410 || DateTime.now().isAfter(deadline)) rethrow;
      }
      await Future<void>.delayed(const Duration(milliseconds: 25));
    }
  }

  /// Waits until the bridge has answered the agent's request [id], and answers
  /// the frame it wrote.
  Future<String> waitForAnswer(
    String id, {
    Duration timeout = const Duration(seconds: 5),
  }) async {
    final deadline = DateTime.now().add(timeout);
    while (DateTime.now().isBefore(deadline)) {
      for (final answer in await agentAnswers()) {
        if (answer['id'] == id) return answer['body'] as String;
      }
      await Future<void>.delayed(const Duration(milliseconds: 25));
    }
    // The fixture's own diagnostics: which generations the agent started, what
    // the bridge asked it, and what it answered. A missing reply is either a
    // request that never reached the session or a write to a retired pipe, and
    // this says which.
    throw StateError(
      "the bridge never answered the agent's request $id\n${await _diagnostics()}",
    );
  }

  /// What the fixture recorded, as one line, for a failure message.
  Future<String> _diagnostics() async {
    try {
      final json = await _agentCallsPayload();
      return 'generations=${json['generations']} '
          'frames=${[for (final f in (json['frames'] as List? ?? const [])) (f as Map)['method']]} '
          'answers=${json['answers']} '
          'controlAnswers=${json['controlAnswers']}';
    } catch (error) {
      return 'the fixture\'s diagnostics could not be read: $error';
    }
  }

  /// Waits until the scripted agent has received [method], and answers its
  /// params. A write is asserted against what the agent got, not against the
  /// status the bridge answered with.
  ///
  /// [containing] narrows the match to the frame carrying that text: several
  /// features prompt the agent, so a test that asserts its own write must say
  /// which one it is, or it asserts whichever arrived first.
  Future<String> waitForCall(
    String method, {
    bool control = false,
    String? containing,
    Duration timeout = const Duration(seconds: 5),
  }) async {
    final deadline = DateTime.now().add(timeout);
    while (DateTime.now().isBefore(deadline)) {
      for (final call in await agentCalls(control: control)) {
        if (call['method'] != method) continue;
        final params = call['params'] as String;
        if (containing == null || params.contains(containing)) return params;
      }
      await Future<void>.delayed(const Duration(milliseconds: 25));
    }
    final seen = [
      for (final call in await agentCalls(control: control)) call['method'],
    ];
    throw StateError(
      'the scripted agent never received $method'
      '${containing == null ? '' : ' carrying $containing'}; it saw $seen',
    );
  }
}

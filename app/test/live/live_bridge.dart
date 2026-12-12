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
  if (socket.isEmpty || seedsPath.isEmpty) return null;
  // flutter_test's binding answers every HttpClient with 400; this bridge is a
  // real one on a unix socket, and the production transport is what the app
  // would use to reach it.
  HttpOverrides.global = null;
  final seeds =
      jsonDecode(File(seedsPath).readAsStringSync()) as Map<String, dynamic>;
  return LiveBridge(client: BridgeClient(unixTransport(socket)), seeds: seeds);
}

/// One seeded bridge: the production client, and the ids the fixture created.
class LiveBridge {
  LiveBridge({required this.client, required this.seeds});

  final BridgeClient client;

  /// What the fixture seeded, as `studioSeeds` in
  /// `web/bridge/studio_live_test.go`.
  final Map<String, dynamic> seeds;

  /// The registered project's root, the project every live read is about.
  String get project => seeds['project'] as String;

  /// The repository the fixture registered, beside the harness's own.
  String get repo => seeds['repo'] as String;

  /// The PAT credential the fixture registered.
  String get credential => seeds['credential'] as String;

  /// A per-area id the area's own task seeded, or empty when it seeded none.
  String extra(String name) =>
      (seeds['extra'] as Map<String, dynamic>?)?[name] as String? ?? '';
}

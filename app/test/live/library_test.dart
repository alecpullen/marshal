import 'package:flutter_test/flutter_test.dart';

import 'live_bridge.dart';

/// The Library — skills, plugins and memory — against the bridge
/// `TestStudioAgainstTheBridge` serves.
///
/// The fixture installs nothing, so every read is empty: what these pin is
/// that each route answers the envelope the client decodes, with the query
/// keys it sends. That is the class of fault PR 215 was — a list read bare
/// where the bridge wraps it, and a query key the bridge does not read.
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  group('library', () {
    test('skills answers the scope it is asked for', () async {
      expect(await live!.client.skills(scope: 'global'), isEmpty);
    }, skip: skip);

    test('plugins answers the scope it is asked for', () async {
      expect(await live!.client.plugins(scope: 'global'), isEmpty);
    }, skip: skip);

    test('memory answers the project it is asked for', () async {
      // The route refuses a blank project, so this also pins that the query
      // key it reads is the one the client sends.
      expect(await live!.client.memory(project: live.project), isEmpty);
    }, skip: skip);

    test('memory suggestions answer the project they are asked for', () async {
      expect(
        await live!.client.memorySuggestions(project: live.project),
        isEmpty,
      );
    }, skip: skip);
  });
}

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart' show Density;
import 'package:marshal_app/src/ui/floor/parked_transcript_body.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

/// A worker's session on a host the home cannot reach shows the last
/// transcript the home can read and says it is stale (multi-host factory
/// design H9, decision 3).
void main() {
  testWidgets('an unreachable host shows its saved transcript, marked stale', (
    tester,
  ) async {
    final store = ParkedTranscriptStore.preset(
      status: ParkedTranscriptStatus.ready,
      snapshot: StackSnapshot(
        sessionID: 'sess-impl',
        rev: 1,
        roots: const [],
        nodes: const [],
      ),
      readAt: DateTime.utc(2026, 12, 20, 11, 40),
    );
    await pumpKit(
      tester,
      SizedBox(
        height: 520,
        child: ParkedTranscriptBody(
          store: store,
          density: Density.comfortable,
          now: DateTime.utc(2026, 12, 20, 12),
          host: 'home',
          unreachableHost: 'strix',
          live: () => const SizedBox.shrink(),
        ),
      ),
      width: 900,
      height: 600,
    );

    expect(find.text('Unreachable — stale'), findsOneWidget);
    expect(find.text('Parked — not live'), findsNothing);
    expect(
      find.textContaining('strix is unreachable'),
      findsOneWidget,
    );
  });

  testWidgets('a parked worker is still marked parked, not unreachable', (
    tester,
  ) async {
    final store = ParkedTranscriptStore.preset(
      status: ParkedTranscriptStatus.ready,
      snapshot: StackSnapshot(
        sessionID: 'sess-impl',
        rev: 1,
        roots: const [],
        nodes: const [],
      ),
      readAt: DateTime.utc(2026, 12, 20, 11, 40),
    );
    await pumpKit(
      tester,
      SizedBox(
        height: 520,
        child: ParkedTranscriptBody(
          store: store,
          density: Density.comfortable,
          now: DateTime.utc(2026, 12, 20, 12),
          host: 'home',
          live: () => const SizedBox.shrink(),
        ),
      ),
      width: 900,
      height: 600,
    );

    expect(find.text('Parked — not live'), findsOneWidget);
    expect(find.text('Unreachable — stale'), findsNothing);
  });
}

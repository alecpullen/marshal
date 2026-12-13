import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/overview/overview.dart';

import '../support/screens.dart';

/// The Overview with more than one host in scope: a line says which host it
/// happened on, and a host that did not answer is named under the card rather
/// than dropped from it.
void main() {
  final now = DateTime.utc(2026, 11, 17, 4, 12);

  Widget show(OverviewModel overview, {bool manyHosts = true}) => EmberApp(
    brightness: Brightness.light,
    home: Overview(
      overview: overview,
      now: now,
      hosts: shellHosts,
      manyHosts: manyHosts,
      onRetry: () {},
    ),
  );

  OverviewModel model({
    FleetAudit audit = const FleetAudit(),
    FleetUsage? usageByProject,
  }) => OverviewModel(
    needsYou: const [],
    running: const [],
    needsYouTotal: 0,
    sources: const [],
    projects: const [],
    capacity: const [],
    spend: null,
    activity: [
      for (final sourced in audit.events) sourced.event,
    ],
    sourcedActivity: audit.events,
    audit: audit,
    usageByProject: usageByProject,
  );

  testWidgets('an activity line names its host when several are in scope', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1440, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      show(
        model(
          audit: FleetAudit(
            readings: [
              HostReading(
                host: 'local',
                at: now,
                value: [
                  AuditEvent(ts: now.toIso8601String(), event: 'agent.spawn'),
                ],
              ),
              HostReading(
                host: 'studio',
                at: now,
                value: [
                  AuditEvent(ts: now.toIso8601String(), event: 'agent.stop'),
                ],
              ),
            ],
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    // Two hosts: each row says which one it happened on.
    expect(find.text('local · Agent spawn'), findsOneWidget);
    expect(find.text('studio · Agent stop'), findsOneWidget);
  });

  testWidgets('a host that did not answer is named under the card', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1440, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      show(
        model(
          audit: FleetAudit(
            readings: [
              HostReading(
                host: 'local',
                at: now,
                value: [
                  AuditEvent(ts: now.toIso8601String(), event: 'agent.spawn'),
                ],
              ),
              HostReading(
                host: 'build-box',
                at: now,
                failure: 'connection refused',
              ),
            ],
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    // The feed that answered still shows, and the gap says where.
    expect(find.text('Agent spawn'), findsNothing);
    expect(find.textContaining('Agent spawn'), findsOneWidget);
    expect(
      find.text('build-box did not answer: connection refused'),
      findsOneWidget,
    );
  });

  testWidgets('one host names no host on its lines', (tester) async {
    tester.view.physicalSize = const Size(1440, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      show(
        model(
          audit: FleetAudit(
            readings: [
              HostReading(
                host: 'local',
                at: now,
                value: [
                  AuditEvent(ts: now.toIso8601String(), event: 'agent.spawn'),
                ],
              ),
            ],
          ),
        ),
        manyHosts: false,
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Agent spawn'), findsOneWidget);
    expect(find.text('local · Agent spawn'), findsNothing);
  });
}

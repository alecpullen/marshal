import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/model/audit_log_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/audit_section.dart';

/// A record a test writes, with the actor, route and place it cares about.
contract.AuditRecord _record({
  required String ts,
  required String route,
  contract.Actor actor = const contract.Actor(kind: 'person', name: 'alice'),
  String surface = 'web',
  String? project,
  int status = 200,
  String? reason,
  List<contract.AuditChange> changes = const [],
}) => contract.AuditRecord(
  ts: ts,
  actor: actor,
  surface: surface,
  method: 'PUT',
  route: route,
  project: project,
  status: status,
  reason: reason,
  changes: changes,
);

/// Settings' Audit section (D2): a settings write shows a short form of what
/// changed under its route, and its sheet names every changed field.
void main() {
  final now = DateTime.utc(2026, 12, 17, 4);

  Future<void> pump(WidgetTester tester, AuditLogModel model) async {
    tester.view.physicalSize = const Size(1000, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: AuditSection(model: model),
      ),
    );
  }

  /// The log the tests share: a record whose changed fields carry values, one
  /// whose changed fields are named alone, and one with no changes at all.
  AuditLogModel log() => AuditLogModel.fixture(
    records: [
      _record(
        ts: '2026-12-17T03:55:00Z',
        route: 'PUT /api/factory/host-settings',
        changes: const [
          contract.AuditChange(field: 'lanes', value: '16'),
          contract.AuditChange(field: 'checkoutGrace', value: '5m'),
        ],
      ),
      _record(
        ts: '2026-12-17T03:54:00Z',
        route: 'PUT /api/factory/host-settings',
        actor: const contract.Actor(kind: 'person', name: 'bob'),
        changes: const [
          contract.AuditChange(field: 'maxRounds'),
          contract.AuditChange(field: 'attempts'),
        ],
      ),
      _record(
        ts: '2026-12-17T03:50:00Z',
        route: 'POST /api/projects',
        project: '/srv/widgets',
      ),
    ],
    now: () => now,
  );

  testWidgets('a row adds a short form of what changed under its route', (
    tester,
  ) async {
    final model = log();
    addTearDown(model.dispose);
    await pump(tester, model);

    expect(
      find.text('From the Studio · lanes → 16 · checkoutGrace → 5m'),
      findsOneWidget,
    );
    expect(find.text('From the Studio · maxRounds · attempts'), findsOneWidget);
    // A record with no changes shows no short form: its line is what it always
    // was.
    expect(find.text('From the Studio'), findsOneWidget);
  });

  testWidgets('a row names no route', (tester) async {
    final model = AuditLogModel.fixture(
      records: [
        _record(
          ts: '2026-12-17T03:55:00Z',
          route: 'PUT /api/factory/host-settings',
          changes: const [contract.AuditChange(field: 'lanes', value: '16')],
        ),
      ],
      now: () => now,
    );
    addTearDown(model.dispose);
    await pump(tester, model);

    expect(find.text('From the Studio · lanes → 16'), findsOneWidget);
    expect(find.textContaining('/api/'), findsNothing);
    expect(find.text('From this computer'), findsNothing);
  });

  testWidgets('a refusal with no reason ends at the word', (tester) async {
    final model = AuditLogModel.fixture(
      records: [
        _record(
          ts: '2026-12-17T03:55:00Z',
          route: 'POST /api/projects',
          status: 409,
        ),
      ],
      now: () => now,
    );
    addTearDown(model.dispose);
    await pump(tester, model);

    expect(find.text('From the Studio · Refused'), findsOneWidget);
  });

  testWidgets('a refusal with a reason gives it', (tester) async {
    final model = AuditLogModel.fixture(
      records: [
        _record(
          ts: '2026-12-17T03:55:00Z',
          route: 'POST /api/factory/items/{id}/commands',
          surface: 'socket',
          status: 409,
          reason: 'the item is not a draft',
        ),
      ],
      now: () => now,
    );
    addTearDown(model.dispose);
    await pump(tester, model);

    expect(
      find.text('From this computer · Refused: the item is not a draft'),
      findsOneWidget,
    );
  });

  testWidgets('the detail still shows the route', (tester) async {
    final model = AuditLogModel.fixture(
      records: [
        _record(
          ts: '2026-12-17T03:55:00Z',
          route: 'POST /api/projects',
          project: '/srv/widgets',
        ),
      ],
      now: () => now,
    );
    addTearDown(model.dispose);
    await pump(tester, model);

    await tester.tap(find.text('alice added project widgets'));
    await tester.pumpAndSettle();

    expect(find.text('POST /api/projects'), findsOneWidget);
    expect(find.text('Web'), findsOneWidget);
  });

  testWidgets('a record with changes shows what changed in its sheet', (
    tester,
  ) async {
    final model = log();
    addTearDown(model.dispose);
    await pump(tester, model);

    // One line per field: a value where one was recorded.
    await tester.tap(find.text('alice changed something'));
    await tester.pumpAndSettle();
    expect(find.text('What changed'), findsOneWidget);
    expect(find.text('lanes → 16'), findsOneWidget);
    expect(find.text('checkoutGrace → 5m'), findsOneWidget);
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();

    // The field's name alone where no value was recorded.
    await tester.tap(find.text('bob changed something'));
    await tester.pumpAndSettle();
    expect(find.text('What changed'), findsOneWidget);
    expect(find.text('maxRounds'), findsOneWidget);
    expect(find.text('attempts'), findsOneWidget);
    expect(find.text('lanes → 16'), findsNothing);
    expect(find.text('checkoutGrace → 5m'), findsNothing);
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();

    // A record with no changes draws no block at all.
    await tester.tap(find.text('alice added project widgets'));
    await tester.pumpAndSettle();
    expect(find.text('What changed'), findsNothing);
  });
}

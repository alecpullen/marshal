import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/fleet_profiles.dart';
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/model/fleet_store.dart' show HostView;
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/hosts_section.dart';

import '../../support/kit.dart';

/// Settings › Hosts after what a person does and what the fleet reports: the
/// list and a detail open on a host follow the fleet store, an added host is
/// listed, and a removed one leaves the list and closes its detail.
class _Runner implements FleetProfiles {
  final calls = <String>[];

  @override
  bool get supported => true;

  @override
  Future<void> add(String name, String destination) async =>
      calls.add('add $name');

  @override
  Future<void> remove(String name) async => calls.add('remove $name');
}

/// A stand-in for the fleet store: the rows it holds, and the change it tells.
class _Fleet extends ChangeNotifier {
  _Fleet(this.rows);

  List<HostView> rows;

  void set(List<HostView> next) {
    rows = next;
    notifyListeners();
  }
}

HostView host(String name, HostReach reach) => HostView(
  name: name,
  kind: HostKind.server,
  reach: reach,
  lastContact: DateTime.utc(2026, 11, 17, 4, 4),
  destination: 'me@$name',
);

void main() {
  final now = DateTime.utc(2026, 11, 17, 4, 8);

  Future<void> pump(WidgetTester tester, HostsModel model) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HostsSection(model: model, now: now),
      ),
    );
    await tester.pumpAndSettle();
  }

  testWidgets('an added host is listed', (tester) async {
    final fleet = _Fleet([host('alpha', HostReach.live)]);
    addTearDown(fleet.dispose);
    final runner = _Runner();
    final model = HostsModel(
      () => fleet.rows,
      profiles: runner,
      fleet: fleet,
      // Discovery finds the host the person named.
      rediscover: () async =>
          fleet.rows = [...fleet.rows, host('beta', HostReach.live)],
    );
    addTearDown(model.dispose);
    await model.load();
    await pump(tester, model);
    expect(find.text('beta'), findsNothing);

    await tester.runAsync(
      () => model.add(const HostDraft(name: 'beta', destination: 'me@beta')),
    );
    await tester.pumpAndSettle();

    expect(find.text('beta'), findsOneWidget);
  });

  testWidgets('a removed host leaves the list and closes its detail', (
    tester,
  ) async {
    final fleet = _Fleet([
      host('alpha', HostReach.live),
      host('beta', HostReach.live),
    ]);
    addTearDown(fleet.dispose);
    final model = HostsModel(
      () => fleet.rows,
      profiles: _Runner(),
      fleet: fleet,
      forget: (name) => fleet.rows = [
        for (final row in fleet.rows)
          if (row.name != name) row,
      ],
    );
    addTearDown(model.dispose);
    await model.load();
    await pump(tester, model);

    await tester.tap(find.text('beta'));
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsOneWidget);

    await tester.tap(find.widgetWithText(Btn, 'Remove…'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Btn, 'Remove').last);
    await tester.pumpAndSettle();

    expect(find.byType(Sheet), findsNothing, reason: 'the detail closed');
    expect(find.text('beta'), findsNothing, reason: 'the row left the list');
    expect(find.text('alpha'), findsOneWidget);
  });

  testWidgets('a detail open on a host follows what the fleet says of it', (
    tester,
  ) async {
    final fleet = _Fleet([host('alpha', HostReach.live)]);
    addTearDown(fleet.dispose);
    final model = HostsModel(() => fleet.rows, fleet: fleet);
    addTearDown(model.dispose);
    await model.load();
    await pump(tester, model);

    await tester.tap(find.text('alpha'));
    await tester.pumpAndSettle();
    expect(
      find.descendant(of: find.byType(Sheet), matching: find.text('live')),
      findsOneWidget,
    );

    // The host stopped answering while the person was reading its detail.
    fleet.set([host('alpha', HostReach.unreachable)]);
    await tester.pumpAndSettle();

    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.textContaining('unreachable'),
      ),
      findsWidgets,
    );
    expect(
      find.descendant(of: find.byType(Sheet), matching: find.text('live')),
      findsNothing,
    );
  });

  testWidgets('a host that left the fleet is said to be gone', (tester) async {
    final fleet = _Fleet([
      host('alpha', HostReach.live),
      host('beta', HostReach.live),
    ]);
    addTearDown(fleet.dispose);
    final model = HostsModel(() => fleet.rows, fleet: fleet);
    addTearDown(model.dispose);
    await model.load();
    await pump(tester, model);

    await tester.tap(find.text('beta'));
    await tester.pumpAndSettle();
    fleet.set([host('alpha', HostReach.live)]);
    await tester.pumpAndSettle();

    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.textContaining('no longer one of this daemon'),
      ),
      findsOneWidget,
    );
  });
}

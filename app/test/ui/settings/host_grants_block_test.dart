import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/host_grants_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/host_grants_block.dart';

import '../../support/kit.dart';

/// One origin's factory grant on this host, as the owner reads it in this
/// host's Settings (multi-host factory design H4, H9).
HostGrantRow _grant(
  String id, {
  String origin = 'home-instance',
  String projectID = '/home/u/alpha',
  bool factoryWorker = true,
  bool revoked = false,
}) => HostGrantRow(
  id: id,
  origin: origin,
  projectID: projectID,
  factoryWorker: factoryWorker,
  revoked: revoked,
);

void main() {
  testWidgets('the owner sees each origin and project, and whether granted', (
    tester,
  ) async {
    final model = HostGrantsModel.fixture(
      rows: [
        _grant('g-1'),
        _grant('g-2', origin: 'other-home', revoked: true),
      ],
    );
    await pumpKit(
      tester,
      SizedBox(width: 720, child: HostGrantsBlock(model: model)),
      width: 800,
      height: 900,
    );

    expect(find.text('home-instance'), findsOneWidget);
    expect(find.text('/home/u/alpha'), findsNWidgets(2));
    expect(find.text('Factory work granted'), findsOneWidget);
    expect(find.text('Revoked'), findsOneWidget);
    expect(find.text('other-home'), findsOneWidget);
    // A revoked grant offers no revocation of its own.
    expect(find.text('Revoke'), findsOneWidget);
  });

  testWidgets('revoking is confirmed, and the confirmation says what it stops', (
    tester,
  ) async {
    final revoked = <String>[];
    final model = HostGrantsModel.fixture(
      rows: [_grant('g-1')],
      onRevoke: (id) async => revoked.add(id),
    );
    await pumpKit(
      tester,
      SizedBox(width: 720, child: HostGrantsBlock(model: model)),
      width: 800,
      height: 900,
    );

    await tester.tap(find.text('Revoke'));
    await tester.pumpAndSettle();

    // The confirmation names the origin and says revoking stops the work it is
    // running on this host.
    expect(
      find.text('Revoke factory work from home-instance?'),
      findsOneWidget,
    );
    expect(find.text(revokeHostGrantBody), findsOneWidget);
    expect(revokeHostGrantBody, contains('stops the factory work'));

    // Keeping the grant revokes nothing.
    await tester.tap(find.text('Keep the grant'));
    await tester.pumpAndSettle();
    expect(revoked, isEmpty);

    // Confirming it revokes the grant.
    await tester.tap(find.text('Revoke'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Revoke the grant'));
    await tester.pumpAndSettle();
    expect(revoked, ['g-1']);
  });

  testWidgets('a host with no grants says so, and still offers a grant', (
    tester,
  ) async {
    final model = HostGrantsModel.fixture(rows: const []);
    await pumpKit(
      tester,
      SizedBox(width: 720, child: HostGrantsBlock(model: model)),
      width: 800,
      height: 900,
    );

    expect(
      find.textContaining('No home has been granted factory work'),
      findsOneWidget,
    );
    expect(find.text('Grant factory work'), findsOneWidget);
  });

  testWidgets('a refused grant says so on a host with no grants yet', (
    tester,
  ) async {
    final model = HostGrantsModel.fixture(
      rows: const [],
      onGrant: (origin, projectID) async =>
          throw Exception('this host already holds a grant for that home'),
    );
    await pumpKit(
      tester,
      SizedBox(width: 720, child: HostGrantsBlock(model: model)),
      width: 800,
      height: 900,
    );

    await tester.enterText(find.widgetWithText(Field, 'Home'), 'home-1');
    await tester.enterText(
      find.widgetWithText(Field, 'Project'),
      '/home/u/alpha',
    );
    await tester.pump();
    await tester.tap(find.text('Grant factory work'));
    await tester.pumpAndSettle();

    // The refusal is shown beside the empty list, and the form stays offered.
    expect(model.failure, isNotNull);
    expect(
      find.textContaining('this host already holds a grant'),
      findsOneWidget,
    );
    expect(
      find.textContaining('No home has been granted factory work'),
      findsOneWidget,
    );
    expect(find.text('Grant factory work'), findsOneWidget);
  });
}

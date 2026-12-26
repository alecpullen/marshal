import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show ProjectSettingsVersion;
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/ui/project/defaults_tab.dart';

import '../../support/kit.dart';

void main() {
  testWidgets('the defaults tab removes one and saves', (tester) async {
    final stored = ProjectSettings.fromJson({
      'intake': {'repoId': 'repo-1'},
      'factoryDefaults': {
        'targetBranch': 'main',
        'checksNotWaited': [
          {
            'kind': 'commit_status',
            'name': 'Delete preview Worker',
            'appId': 0,
          },
        ],
      },
    });
    ProjectSettings? written;
    final model = ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      now: () => DateTime.utc(2026, 12, 26, 12),
      read: () async => ProjectSettingsVersion(settings: stored, etag: '"v1"'),
      write: (settings, etag) async {
        written = settings;
        return ProjectSettingsVersion(settings: settings, etag: '"v2"');
      },
    );
    addTearDown(model.dispose);
    await tester.runAsync(model.load);
    await tester.pump();

    await pumpKit(
      tester,
      DefaultsTab(model: model, now: DateTime.utc(2026, 12, 26, 12)),
      width: 800,
      height: 4000,
    );
    await tester.pump();

    expect(find.text("Checks it doesn't wait for"), findsOneWidget);
    expect(find.text('1 check'), findsOneWidget);

    await tester.tap(find.text("Checks it doesn't wait for"));
    await tester.pumpAndSettle();

    expect(find.text('Delete preview Worker'), findsOneWidget);
    await tester.tap(find.text('Remove'));
    await tester.pumpAndSettle();

    expect(model.draft!.checksNotWaited, isEmpty);

    await tester.runAsync(model.save);
    await tester.pump();

    expect(written, isNotNull);
    final json = written!.toJson();
    final defaults = json['factoryDefaults'] as Map<String, dynamic>?;
    expect(defaults?['targetBranch'], 'main');
    expect(defaults?.containsKey('checksNotWaited') ?? false, isFalse);
  });
}

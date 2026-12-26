import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show ProjectSettingsVersion;
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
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

  testWidgets('the mode is saved and unknown members stay', (tester) async {
    final stored = ProjectSettings.fromJson({
      'intake': {'repoId': 'repo-1'},
      'quickChecks': {'nits': 'record', 'futureUse': 'keep-me'},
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

    final row = find.text('Second look at nits');
    expect(row, findsOneWidget);
    expect(
      find.text(
        'A quick decisions model points out small notes that may matter. It '
        'never sends work back.',
      ),
      findsOneWidget,
    );
    await tester.ensureVisible(row);
    await tester.tap(row);
    await tester.pumpAndSettle();

    await tester.tap(
      find.descendant(of: find.byType(Sheet), matching: find.text('On')),
    );
    await tester.pumpAndSettle();
    expect(model.draft!.quickChecksNits, 'on');

    await tester.runAsync(model.save);
    await tester.pump();

    expect(written, isNotNull);
    final json = written!.toJson();
    expect(json['quickChecks'], {'nits': 'on', 'futureUse': 'keep-me'});
  });

  testWidgets('a mode needs a model', (tester) async {
    final stored = ProjectSettings.fromJson({
      'intake': {'repoId': 'repo-1'},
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

    final row = find.text("Look at a worker's screens");
    expect(row, findsOneWidget);
    expect(
      find.text(
        'Quick decisions look at the pictures a worker made and tell the '
        'reviewer where to look.',
      ),
      findsOneWidget,
    );
    await tester.ensureVisible(row);
    await tester.tap(row);
    await tester.pumpAndSettle();

    await tester.tap(
      find.descendant(of: find.byType(Sheet), matching: find.text('On')),
    );
    await tester.pumpAndSettle();
    expect(model.draft!.quickChecksScreens, '');
    expect(find.text('Choose a second look model first.'), findsOneWidget);

    await tester.tap(find.text('Second look model'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(EditableText).last, 'd/model');
    await tester.pump();
    await tester.tap(find.text('Use this model as typed'));
    await tester.pump();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    // The pick is held in the sheet until the mode is answered.
    expect(model.draft!.quickChecksScreensModel, '');
    expect(find.text('d/model'), findsOneWidget);

    await tester.tap(
      find.descendant(of: find.byType(Sheet), matching: find.text('On')),
    );
    await tester.pumpAndSettle();
    expect(model.draft!.quickChecksScreens, 'on');
    expect(model.draft!.quickChecksScreensModel, 'd/model');

    await tester.runAsync(model.save);
    await tester.pump();

    expect(written, isNotNull);
    final json = written!.toJson();
    expect(json['quickChecks'], {'screens': 'on', 'screensModel': 'd/model'});

    // Turning it back to Off drops the mode and keeps the model.
    await tester.ensureVisible(row);
    await tester.tap(row);
    await tester.pumpAndSettle();
    await tester.tap(
      find.descendant(of: find.byType(Sheet), matching: find.text('Off')),
    );
    await tester.pumpAndSettle();
    expect(model.draft!.quickChecksScreens, '');
    expect(model.draft!.quickChecksScreensModel, 'd/model');
    await tester.runAsync(model.save);
    await tester.pump();
    expect(written!.toJson()['quickChecks'], {'screensModel': 'd/model'});
  });

  testWidgets('a cancelled pick is not kept', (tester) async {
    final stored = ProjectSettings.fromJson({
      'intake': {'repoId': 'repo-1'},
    });
    final model = ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      now: () => DateTime.utc(2026, 12, 26, 12),
      read: () async => ProjectSettingsVersion(settings: stored, etag: '"v1"'),
      write: (settings, etag) async =>
          ProjectSettingsVersion(settings: settings, etag: '"v2"'),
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

    final row = find.text("Look at a worker's screens");
    await tester.ensureVisible(row);
    await tester.tap(row);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Second look model'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(EditableText).last, 'd/model');
    await tester.pump();
    await tester.tap(find.text('Use this model as typed'));
    await tester.pump();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    await tester.tap(
      find.descendant(of: find.byType(Sheet), matching: find.text('Cancel')),
    );
    await tester.pumpAndSettle();
    expect(model.draft!.quickChecksScreensModel, '');
    expect(model.draft!.quickChecksScreens, '');
  });

  testWidgets('a stored screens look is read back', (tester) async {
    final stored = ProjectSettings.fromJson({
      'intake': {'repoId': 'repo-1'},
      'quickChecks': {'screens': 'record', 'screensModel': 'd/model'},
    });
    final model = ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      now: () => DateTime.utc(2026, 12, 26, 12),
      read: () async => ProjectSettingsVersion(settings: stored, etag: '"v1"'),
      write: (settings, etag) async =>
          ProjectSettingsVersion(settings: settings, etag: '"v2"'),
    );
    addTearDown(model.dispose);
    await tester.runAsync(model.load);
    await tester.pump();
    expect(model.draft!.quickChecksScreens, 'record');
    expect(model.draft!.quickChecksScreensModel, 'd/model');
  });
}

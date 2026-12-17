import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show ProjectSettingsVersion;
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/model/marshal_access_model.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/project/defaults_tab.dart';

/// The Defaults tab's "What Marshal may do here" section: what the project
/// stores, what it resolves to, and what a person may change.
void main() {
  ProjectModel model() => ProjectModel(
    root: '/home/u/alpha',
    name: 'alpha',
    now: () => DateTime.utc(2026, 11, 17, 4, 12),
    read: () async => ProjectSettingsVersion(
      settings: contract.ProjectSettings.fromJson({
        'routing': {'profile': 'balanced'},
        'mode': 'act',
        'intake': {'repoId': 'repo-1'},
        'factoryDefaults': {'targetBranch': 'main', 'maxRounds': 3},
      }),
      etag: 'v1',
    ),
    write: (next, etag) async =>
        ProjectSettingsVersion(settings: next, etag: 'v2'),
  );

  Future<void> pump(
    WidgetTester tester, {
    required MarshalAccessModel access,
  }) async {
    tester.view.physicalSize = const Size(1200, 2600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    // The tab draws its sections from the document the page has read, so the
    // read happens before the pump, as the page does it.
    final project = model();
    await project.load();
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          child: DefaultsTab(model: project, access: access),
        ),
      ),
    );
    await tester.pumpAndSettle();
  }

  testWidgets('the section lists every field with its effective value', (
    tester,
  ) async {
    await pump(
      tester,
      access: MarshalAccessModel.fixture(
        view: marshalAccessFixture(
          stored: const contract.MarshalFactoryAccess(createDraft: true),
        ),
      ),
    );

    expect(find.text('WHAT MARSHAL MAY DO HERE'), findsOneWidget);
    for (final (_, label) in marshalAccessFields) {
      expect(find.text(label), findsOneWidget);
    }
    expect(find.text('Approve on its own authority'), findsOneWidget);
    // The stored choice, and beside it what it resolves to.
    expect(find.text('Allowed'), findsWidgets);
    expect(find.text('Inherited'), findsWidgets);
  });

  testWidgets('a denied field says so', (tester) async {
    await pump(
      tester,
      access: MarshalAccessModel.fixture(
        view: marshalAccessFixture(
          stored: const contract.MarshalFactoryAccess(createDraft: false),
        ),
      ),
    );

    expect(find.text('Denied'), findsOneWidget);
    expect(find.text('Not allowed'), findsWidgets);
  });

  testWidgets('a view the bridge will not let a person edit is disabled', (
    tester,
  ) async {
    await pump(
      tester,
      access: MarshalAccessModel.fixture(
        view: marshalAccessFixture(editable: false),
      ),
    );

    // The rows are still drawn, so a person can read what is in force, and the
    // one tooltip says why they cannot change it.
    expect(find.text('Read the factory'), findsOneWidget);
    expect(
      find.byWidgetPredicate(
        (widget) =>
            widget is Tip &&
            widget.message.contains('cannot be changed from here'),
      ),
      findsOneWidget,
    );
  });

  testWidgets('a project with no id says the access cannot be set', (
    tester,
  ) async {
    await pump(
      tester,
      access: MarshalAccessModel(
        projectId: '',
        read: () async => marshalAccessFixture(),
        write: (_) async => marshalAccessFixture(),
      ),
    );

    expect(find.textContaining('has no id on its host yet'), findsOneWidget);
    expect(find.text('Read the factory'), findsNothing);
  });
}

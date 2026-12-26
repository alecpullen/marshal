import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show ProjectSettingsVersion;
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/project/picture_review_sheet.dart';

ProjectModel _model({
  Map<String, Object?>? pictureReview,
  Future<void> Function(String ref, String value)? putSecret,
  bool quickModel = true,
}) => ProjectModel(
  root: '/home/u/alpha',
  name: 'alpha',
  now: () => DateTime.utc(2026, 11, 17, 4, 12),
  read: () async => ProjectSettingsVersion(
    settings: contract.ProjectSettings.fromJson({
      'routing': {'profile': 'balanced'},
      'mode': 'act',
      'intake': {'repoId': 'repo-1'},
      'factoryDefaults': {'targetBranch': 'main', 'maxRounds': 3},
      'pictureReview': ?pictureReview,
    }),
    etag: 'v1',
  ),
  write: (next, etag) async =>
      ProjectSettingsVersion(settings: next, etag: 'v2'),
  readModels: () async => const [
    ModelChoice(ref: 'test/vision', provider: 'test', model: 'vision'),
  ],
  readQuickDecisions: () async => quickModel ? 'ollama-cloud/clef:27b' : null,
  putSecret: putSecret,
);

class _Opener extends StatelessWidget {
  const _Opener(this.model);
  final ProjectModel model;

  @override
  Widget build(BuildContext context) => Btn(
    'Open picture review',
    onTap: () => unawaited(showPictureReviewSheet(context, model)),
  );
}

Future<ProjectModel> _open(
  WidgetTester tester, {
  Map<String, Object?>? pictureReview,
  Future<void> Function(String ref, String value)? putSecret,
  bool quickModel = true,
}) async {
  final model = _model(
    pictureReview: pictureReview,
    putSecret: putSecret,
    quickModel: quickModel,
  );
  addTearDown(model.dispose);
  await model.load();
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Center(child: _Opener(model)),
    ),
  );
  await tester.tap(find.text('Open picture review'));
  await tester.pumpAndSettle();
  return model;
}

Future<void> _pickModel(WidgetTester tester, String ref) async {
  await tester.tap(find.text('Model'));
  await tester.pumpAndSettle();
  await tester.enterText(find.byType(EditableText).last, ref);
  await tester.pump();
  await tester.tap(find.text(ref).last);
  await tester.pump();
  await tester.tap(find.widgetWithText(Btn, 'Save'));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('a stored token is never shown', (tester) async {
    await _open(
      tester,
      pictureReview: {
        'enabled': true,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'test/vision',
      },
    );
    expect(find.text('Token: Stored'), findsOneWidget);
    expect(find.text('Read-only project token'), findsNothing);
    expect(find.textContaining('vault:'), findsNothing);

    await tester.tap(find.widgetWithText(Btn, 'Replace'));
    await tester.pumpAndSettle();
    expect(find.text('Read-only project token'), findsOneWidget);
    expect(find.textContaining('vault:'), findsNothing);
  });

  testWidgets('the token is stored before the settings name it', (
    tester,
  ) async {
    final calls = <(String, String)>[];
    String? refDuringStore;
    late ProjectModel model;
    model = _model(
      putSecret: (ref, value) async {
        // The draft does not name the token yet when putSecret is called.
        refDuringStore = model.draft!.pictureReviewTokenRef;
        calls.add((ref, value));
      },
    );
    addTearDown(model.dispose);
    await model.load();
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Center(child: _Opener(model)),
      ),
    );
    await tester.tap(find.text('Open picture review'));
    await tester.pumpAndSettle();

    await tester.tap(find.byType(Toggle));
    await tester.pump();
    await tester.enterText(
      find.byType(EditableText).at(0),
      'https://app.argos-ci.com/team/site',
    );
    await tester.pump();
    await tester.enterText(find.byType(EditableText).at(1), 'the-secret');
    await tester.pump();
    await _pickModel(tester, 'test/vision');

    await tester.tap(find.widgetWithText(Btn, 'Done'));
    await tester.pumpAndSettle();

    expect(calls, [
      ('vault:argos/app-2e-argos-2d-ci-2e-com/team/site', 'the-secret'),
    ]);
    expect(refDuringStore, '');
    expect(
      model.draft!.pictureReviewTokenRef,
      'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
    );
    expect(model.draft!.pictureReviewEnabled, isTrue);
    expect(
      model.draft!.pictureReviewProjectUrl,
      'https://app.argos-ci.com/team/site',
    );
    expect(model.draft!.pictureReviewModel, 'test/vision');
  });

  testWidgets(
    'fields changed during the store do not rewrite what Done saves',
    (tester) async {
      final gate = Completer<void>();
      final model = _model(putSecret: (ref, value) => gate.future);
      addTearDown(model.dispose);
      await model.load();
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Center(child: _Opener(model)),
        ),
      );
      await tester.tap(find.text('Open picture review'));
      await tester.pumpAndSettle();

      await tester.tap(find.byType(Toggle));
      await tester.pump();
      await tester.enterText(
        find.byType(EditableText).at(0),
        'https://app.argos-ci.com/team/site',
      );
      await tester.pump();
      await tester.enterText(find.byType(EditableText).at(1), 'the-secret');
      await tester.pump();
      await _pickModel(tester, 'test/vision');

      await tester.tap(find.widgetWithText(Btn, 'Done'));
      await tester.pump();
      // The person turns it off while the secret store is still awaiting.
      await tester.tap(find.byType(Toggle));
      await tester.pump();
      gate.complete();
      await tester.pumpAndSettle();

      expect(model.draft!.pictureReviewTokenRef, contains('team/site'));
      expect(model.draft!.pictureReviewEnabled, isTrue);
      expect(model.draft!.pictureReviewModel, 'test/vision');
    },
  );

  testWidgets('a token that cannot be stored keeps the sheet open', (
    tester,
  ) async {
    final model = await _open(
      tester,
      putSecret: (ref, value) async =>
          throw const PictureReviewError('no vault'),
    );
    await tester.tap(find.byType(Toggle));
    await tester.pump();
    await tester.enterText(
      find.byType(EditableText).at(0),
      'https://app.argos-ci.com/team/site',
    );
    await tester.pump();
    await tester.enterText(find.byType(EditableText).at(1), 'the-secret');
    await tester.pump();
    await _pickModel(tester, 'test/vision');

    await tester.tap(find.widgetWithText(Btn, 'Done'));
    await tester.pumpAndSettle();

    expect(find.text('no vault'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Done'), findsOneWidget);
    expect(model.draft!.pictureReviewTokenRef, '');
    expect(model.draft!.pictureReviewEnabled, isFalse);
  });

  testWidgets('changing the project address asks for the new token', (
    tester,
  ) async {
    final model = await _open(
      tester,
      pictureReview: {
        'enabled': true,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'test/vision',
      },
    );
    expect(find.text('Token: Stored'), findsOneWidget);
    await tester.enterText(
      find.byType(EditableText).first,
      'https://app.argos-ci.com/team/other',
    );
    await tester.pump();
    expect(find.text('Token: Stored'), findsNothing);
    expect(find.text('Read-only project token'), findsOneWidget);
    expect(find.text('The Argos token is missing.'), findsOneWidget);
    final done = tester.widget<Btn>(find.widgetWithText(Btn, 'Done'));
    expect(done.onTap, isNull);
    expect(model.draft!.pictureReviewProjectUrl, contains('team/site'));
  });

  testWidgets('Done waits for every part', (tester) async {
    await _open(tester);
    Btn done() => tester.widget<Btn>(find.widgetWithText(Btn, 'Done'));
    // Off: Done saves the off setting with whatever is there.
    expect(done().onTap, isNotNull);

    await tester.tap(find.byType(Toggle));
    await tester.pump();
    expect(done().onTap, isNull);
    expect(
      find.text('The Argos project address is not an https project page.'),
      findsOneWidget,
    );

    await tester.enterText(
      find.byType(EditableText).at(0),
      'https://app.argos-ci.com/team/site',
    );
    await tester.pump();
    expect(done().onTap, isNull);
    expect(find.text('The Argos token is missing.'), findsOneWidget);

    await tester.enterText(find.byType(EditableText).at(1), 'the-secret');
    await tester.pump();
    expect(done().onTap, isNull);
    expect(
      find.text('The model that looks at the pictures is missing.'),
      findsOneWidget,
    );

    await _pickModel(tester, 'test/vision');
    expect(done().onTap, isNotNull);
  });

  testWidgets('cancelling during the store leaves the settings alone', (
    tester,
  ) async {
    final gate = Completer<void>();
    final calls = <(String, String)>[];
    final model = _model(
      putSecret: (ref, value) {
        calls.add((ref, value));
        return gate.future;
      },
    );
    addTearDown(model.dispose);
    await model.load();
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Center(child: _Opener(model)),
      ),
    );
    await tester.tap(find.text('Open picture review'));
    await tester.pumpAndSettle();

    await tester.tap(find.byType(Toggle));
    await tester.pump();
    await tester.enterText(
      find.byType(EditableText).at(0),
      'https://app.argos-ci.com/team/site',
    );
    await tester.pump();
    await tester.enterText(find.byType(EditableText).at(1), 'the-secret');
    await tester.pump();
    await _pickModel(tester, 'test/vision');

    await tester.tap(find.widgetWithText(Btn, 'Done'));
    await tester.pump();
    // The sheet is dismissed while the secret store is still awaiting.
    Navigator.of(tester.element(find.text('Picture review'))).maybePop();
    await tester.pumpAndSettle();
    gate.complete();
    await tester.pumpAndSettle();

    expect(calls, hasLength(1));
    expect(model.draft!.pictureReviewEnabled, isFalse);
    expect(model.draft!.pictureReviewProjectUrl, '');
    expect(model.draft!.pictureReviewTokenRef, '');
    expect(model.draft!.pictureReviewModel, '');
  });

  testWidgets('the picker saves the chosen model, not the filter text', (
    tester,
  ) async {
    await _open(tester);
    await tester.tap(find.byType(Toggle));
    await tester.pump();
    await tester.enterText(
      find.byType(EditableText).at(0),
      'https://app.argos-ci.com/team/site',
    );
    await tester.pump();
    await tester.enterText(find.byType(EditableText).at(1), 'the-secret');
    await tester.pump();

    await tester.tap(find.text('Model'));
    await tester.pumpAndSettle();
    // The field filters the list; it is not itself the answer.
    await tester.enterText(find.byType(EditableText).last, 'vision');
    await tester.pump();
    await tester.tap(find.text('test/vision').last);
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Save'));
    await tester.pumpAndSettle();

    expect(find.text('test/vision'), findsOneWidget);
    expect(
      find.text('The model that looks at the pictures is missing.'),
      findsNothing,
    );
  });

  testWidgets('off with an unreadable address waits for a good one', (
    tester,
  ) async {
    final model = await _open(tester);
    Btn done() => tester.widget<Btn>(find.widgetWithText(Btn, 'Done'));
    await tester.enterText(find.byType(EditableText).at(0), 'not-a-url');
    await tester.pump();
    expect(done().onTap, isNull);
    expect(
      find.text('The Argos project address is not an https project page.'),
      findsOneWidget,
    );
    await tester.enterText(
      find.byType(EditableText).at(0),
      'https://app.argos-ci.com/team/site',
    );
    await tester.pump();
    expect(done().onTap, isNotNull);
    expect(model.draft!.pictureReviewEnabled, isFalse);
  });

  testWidgets('off with a typed token but no address says what it needs', (
    tester,
  ) async {
    final calls = <(String, String)>[];
    await _open(
      tester,
      putSecret: (ref, value) async => calls.add((ref, value)),
    );
    Btn done() => tester.widget<Btn>(find.widgetWithText(Btn, 'Done'));
    // Off and empty: nothing blocks Done.
    expect(done().onTap, isNotNull);

    await tester.enterText(find.byType(EditableText).at(1), 'the-secret');
    await tester.pump();
    // The typed token cannot be stored without a project to name it for.
    expect(done().onTap, isNull);
    expect(
      find.text('The Argos token needs the project address it belongs to.'),
      findsOneWidget,
    );

    await tester.enterText(
      find.byType(EditableText).at(0),
      'https://app.argos-ci.com/team/site',
    );
    await tester.pump();
    expect(done().onTap, isNotNull);

    await tester.tap(find.widgetWithText(Btn, 'Done'));
    await tester.pumpAndSettle();
    expect(calls, [
      ('vault:argos/app-2e-argos-2d-ci-2e-com/team/site', 'the-secret'),
    ]);
  });

  testWidgets('an off address change drops the old stored token', (
    tester,
  ) async {
    final model = await _open(
      tester,
      pictureReview: {
        'enabled': true,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'test/vision',
      },
    );
    await tester.tap(find.byType(Toggle));
    await tester.pump();
    await tester.enterText(
      find.byType(EditableText).first,
      'https://app.argos-ci.com/team/other',
    );
    await tester.pump();
    Btn done() => tester.widget<Btn>(find.widgetWithText(Btn, 'Done'));
    expect(done().onTap, isNotNull);

    await tester.tap(find.widgetWithText(Btn, 'Done'));
    await tester.pumpAndSettle();

    expect(model.draft!.pictureReviewEnabled, isFalse);
    expect(
      model.draft!.pictureReviewProjectUrl,
      'https://app.argos-ci.com/team/other',
    );
    // The old project's token reference must not ride along to the new one.
    expect(model.draft!.pictureReviewTokenRef, '');
  });

  testWidgets('Done without a change leaves the project clean', (tester) async {
    final model = await _open(
      tester,
      pictureReview: {
        'enabled': true,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'test/vision',
      },
    );
    expect(model.dirty, isFalse);

    await tester.tap(find.widgetWithText(Btn, 'Done'));
    await tester.pumpAndSettle();

    expect(model.dirty, isFalse);
    expect(model.draft!.pictureReviewEnabled, isTrue);
    expect(
      model.draft!.pictureReviewProjectUrl,
      'https://app.argos-ci.com/team/site',
    );
    expect(
      model.draft!.pictureReviewTokenRef,
      'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
    );
    expect(model.draft!.pictureReviewModel, 'test/vision');
  });

  testWidgets('the first look mode is saved', (tester) async {
    final model = await _open(
      tester,
      pictureReview: {
        'enabled': true,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'test/vision',
      },
    );
    expect(find.text('First look by quick decisions'), findsOneWidget);
    await tester.tap(find.text('Record only'));
    await tester.pump();
    expect(
      find.text(
        'Quick decisions answer too, and only the check\u2019s words change.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.widgetWithText(Btn, 'Done'));
    await tester.pumpAndSettle();
    expect(model.draft!.pictureReviewFirstLook, 'record');

    // Off writes no firstLook member.
    await tester.tap(find.text('Open picture review'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Off').last);
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Done'));
    await tester.pumpAndSettle();
    expect(model.draft!.pictureReviewFirstLook, '');
  });

  testWidgets('a missing model is said', (tester) async {
    await _open(
      tester,
      quickModel: false,
      pictureReview: {
        'enabled': true,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'test/vision',
        'firstLook': 'record',
      },
    );
    expect(
      find.text(
        'Choose a quick decisions model in Settings \u203a Inference first.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.text('On').last);
    await tester.pump();
    expect(
      find.text(
        'Choose a quick decisions model in Settings \u203a Inference first.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('the switch is beside its name and says its state once', (
    tester,
  ) async {
    await _open(tester);
    final name = tester.getRect(find.text('Look at the screens Argos took'));
    final description = tester.getRect(
      find.text('Check changed screens for clear faults'),
    );
    final toggle = tester.getRect(find.byType(Toggle));
    expect(toggle.center.dy, greaterThanOrEqualTo(name.top));
    expect(toggle.center.dy, lessThanOrEqualTo(description.bottom));
    expect(find.text('On'), findsNothing);
    expect(find.text('Off'), findsNothing);
  });

  testWidgets('it fits a 390 px phone', (tester) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await _open(
      tester,
      pictureReview: {
        'enabled': true,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'test/vision',
      },
    );
    await tester.tap(find.widgetWithText(Btn, 'Replace'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(find.widgetWithText(Btn, 'Done'), findsOneWidget);
    expect(
      find.textContaining('never approves anything in Argos'),
      findsOneWidget,
    );
  });
}

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import 'support.dart';

/// A composer whose file list a test supplies.
ComposerModel _model(
  ThreadViewState view, {
  List<String> files = const ['lib/src/theme.dart', 'lib/main.dart'],
  bool noFiles = false,
}) => ComposerModel(
  prompt: (_) async {},
  steer: (_) async {},
  cancel: () async {},
  setMode: (_) async {},
  access: () async =>
      const AccessState(mode: 'act', auto: false, system: false, revision: 1),
  files: noFiles ? null : () => files,
  view: view,
);

void main() {
  testWidgets('@ lists the thread’s files', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), 'look at @th');
    await tester.pumpAndSettle();

    expect(find.text('lib/src/theme.dart'), findsOneWidget);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a chosen file becomes a removable chip', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), 'tidy @th');
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();

    // The path is a chip above the field, not a word in the sentence, and the
    // "@th" that asked for it is gone.
    expect(composer.mentions, ['lib/src/theme.dart']);
    expect(find.text('lib/src/theme.dart'), findsOneWidget);
    expect(view.draft, 'tidy');

    // The chip carries the control that takes it off.
    await tester.tap(find.byTooltip('Remove lib/src/theme.dart'));
    await tester.pumpAndSettle();
    expect(composer.mentions, isEmpty);
    expect(find.text('lib/src/theme.dart'), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a thread without files types @', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view, noFiles: true);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), '@');
    await tester.pumpAndSettle();

    // No menu, and the "@" stays in the field as the person typed it.
    expect(composer.suggestions, isNull);
    expect(find.byType(SuggestionMenu), findsNothing);
    expect(view.draft, '@');

    store.dispose();
    view.dispose();
    composer.dispose();
  });
}

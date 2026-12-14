import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/command_result.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import 'support.dart';

/// A composer that answers its commands from a list the test gives it.
ComposerModel _model(
  ThreadViewState view, {
  List<CommandInfo> commands = const [
    CommandInfo(
      name: 'help',
      description: 'Show the commands',
      kind: 'headless',
    ),
    CommandInfo(
      name: 'review',
      description: 'Review the working diff',
      kind: 'prompt',
      promptBody: 'Review the working diff against main.',
    ),
  ],
  CommandResult result = const CommandResult(text: 'The commands are /help.'),
  Object? failWith,
}) => ComposerModel(
  prompt: (_) async {},
  steer: (_) async {},
  cancel: () async {},
  setMode: (_) async {},
  access: () async =>
      const AccessState(mode: 'act', auto: false, system: false, revision: 1),
  commands: () async => CommandList(commands: commands),
  runCommand: (name, args) async {
    final failure = failWith;
    if (failure != null) throw failure;
    return result;
  },
  view: view,
);

void main() {
  testWidgets('a slash opens the command menu', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), '/');
    await tester.pumpAndSettle();

    expect(find.text('/help'), findsOneWidget);
    expect(find.text('/review'), findsOneWidget);
    expect(find.text('Show the commands'), findsOneWidget);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a chosen headless command shows its text', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), '/help');
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();

    // The result is drawn under the field, named for the command that
    // produced it.
    expect(find.byType(CommandResultView), findsOneWidget);
    expect(find.text('The commands are /help.'), findsOneWidget);
    expect(find.text('/help'), findsOneWidget);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a panel is drawn as rows', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(
      view,
      result: const CommandResult(
        doc: WireDoc(
          title: 'Commands',
          footer: 'esc closes',
          rows: [
            WireRow(header: 'Chat'),
            WireRow(text: '/help', detail: 'Show the commands'),
            WireRow(
              text: '/review',
              detail: 'Review the diff',
              actionLabel: 'run',
            ),
          ],
        ),
      ),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), '/help');
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();

    expect(find.text('Commands'), findsOneWidget);
    // A section header is drawn with the kit's `Label`, which uppercases it.
    expect(find.text('CHAT'), findsOneWidget);
    expect(find.text('/help'), findsWidgets);
    expect(find.text('Show the commands'), findsOneWidget);
    expect(find.text('Review the diff'), findsOneWidget);
    expect(find.text('esc closes'), findsOneWidget);
    // The panel is read-only here: a row's action label is drawn without the
    // action, because its drill-ins and actions are the terminal's.
    expect(find.text('run'), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a command during a turn says to wait', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(
      view,
      failWith: BridgeFailure(409, '{"error":"Wait for the turn to finish."}'),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), '/help');
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();

    expect(find.text('Wait for the turn to finish.'), findsOneWidget);
    expect(find.byType(CommandResultView), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('Enter with nothing to choose sends the line', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final prompts = <String>[];
    final composer = ComposerModel(
      prompt: (text) async => prompts.add(text),
      steer: (_) async {},
      cancel: () async {},
      setMode: (_) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      files: () => const ['lib/main.dart'],
      view: view,
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    // A mention that matches nothing: the menu is open and has no rows.
    await tester.enterText(find.byType(EditableText), 'look at @zzz');
    await tester.pumpAndSettle();
    expect(find.text('No matches'), findsOneWidget);

    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();

    // Enter is the person asking for the line they typed, so an empty menu
    // must not swallow it.
    expect(prompts, ['look at @zzz']);
    expect(find.text('No matches'), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('the field forwards arrows and escape to the open menu', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), '/');
    await tester.pumpAndSettle();
    expect(composer.suggestions!.selected, 0);

    // The menu is drawn where it cannot take focus, so an arrow that moves its
    // selection arrived through the field's own forwarding (design-system.md
    // §10). That is the behaviour the doc describes, and nothing else pins it:
    // the kit's own arrow test drives the menu's focus path, which a composer
    // never takes.
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
    await tester.pumpAndSettle();
    expect(composer.suggestions!.selected, 1);
    expect(
      tester.widget<EditableText>(find.byType(EditableText)).focusNode.hasFocus,
      isTrue,
      reason: 'the field keeps the keyboard while the menu is open',
    );

    await tester.sendKeyEvent(LogicalKeyboardKey.arrowUp);
    await tester.pumpAndSettle();
    expect(composer.suggestions!.selected, 0);

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();

    // Escape closes the list and keeps the line the person typed.
    expect(composer.suggestions, isNull);
    expect(view.draft, '/');

    store.dispose();
    view.dispose();
    composer.dispose();
  });
}

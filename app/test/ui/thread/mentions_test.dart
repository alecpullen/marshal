import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/marshal_reference.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/reference_picker.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import 'support.dart';

/// A composer whose file list a test supplies.
ComposerModel _model(
  ThreadViewState view, {
  List<String> files = const ['lib/src/theme.dart', 'lib/main.dart'],
  bool noFiles = false,
  List<String>? prompts,
  Future<void> Function(String text)? wait,
}) => ComposerModel(
  prompt: (text) async {
    prompts?.add(text);
    await wait?.call(text);
  },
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

  testWidgets('a reference slot keeps @ mentions and sends its block once', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final prompts = <String>[];
    final composer = _model(view, prompts: prompts);
    final reference = MarshalReference(
      kind: MarshalReferenceKind.item,
      host: 'local',
      projectId: 'p-alpha',
      resourceId: 'wo-1',
      name: 'Restack the capture branch',
    );
    var cleared = 0;
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(
        model: composer,
        view: view,
        referenceSlot: ReferenceSlot(
          references: [reference],
          preview: marshalReferenceBlock([reference]),
          onRemove: (_) {},
        ),
        referenceBlock: () => marshalReferenceBlock([reference]),
        onReferenceSent: () => cleared++,
      ),
    );

    // The @ file mention menu still offers files beside the reference slot.
    await tester.enterText(find.byType(EditableText), 'tidy @th');
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(composer.mentions, ['lib/src/theme.dart']);
    expect(find.text('lib/src/theme.dart'), findsOneWidget);
    expect(find.text(reference.label), findsOneWidget);

    // The outbound block goes through the existing prompt path once, and the
    // chips are cleared only after the send was accepted.
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(prompts, hasLength(1));
    expect(prompts.single, contains('tidy'));
    expect('id=wo-1'.allMatches(prompts.single).length, 1);
    expect(cleared, 1);
    expect(view.draft, isEmpty);
    expect(composer.mentions, isEmpty);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a second send while the first is in flight keeps the chips', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final prompts = <String>[];
    final hold = Completer<void>();
    final composer = _model(view, prompts: prompts, wait: (_) => hold.future);
    final reference = MarshalReference(
      kind: MarshalReferenceKind.item,
      host: 'local',
      projectId: 'p-alpha',
      resourceId: 'wo-1',
      name: 'Restack the capture branch',
    );
    var cleared = 0;
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(
        model: composer,
        view: view,
        referenceSlot: ReferenceSlot(
          references: [reference],
          preview: marshalReferenceBlock([reference]),
          onRemove: (_) {},
        ),
        referenceBlock: () => marshalReferenceBlock([reference]),
        onReferenceSent: () => cleared++,
      ),
    );

    await tester.enterText(find.byType(EditableText), 'Coordinate the fix');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send'));
    await tester.pump();
    // A second Send while the first is unacknowledged sends nothing and
    // clears no chip.
    await tester.tap(find.text('Send'));
    await tester.pump();
    expect(prompts, hasLength(1));
    expect(cleared, 0, reason: 'the chips stay until the send is acknowledged');
    expect(find.text(reference.label), findsOneWidget);

    hold.complete();
    await tester.pumpAndSettle();
    expect(cleared, 1);
    expect(view.draft, isEmpty);

    store.dispose();
    view.dispose();
    composer.dispose();
  });
}

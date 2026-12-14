import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import 'support.dart';

/// A composer whose paperclip returns the file a test gives it.
ComposerModel _model(
  ThreadViewState view, {
  ({String name, Uint8List bytes})? chosen,
}) => ComposerModel(
  prompt: (_) async {},
  steer: (_) async {},
  cancel: () async {},
  setMode: (_) async {},
  access: () async =>
      const AccessState(mode: 'act', auto: false, system: false, revision: 1),
  pick: () async => chosen,
  view: view,
);

void main() {
  testWidgets('a text file attaches and becomes a chip', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(
      view,
      chosen: (
        name: 'notes.txt',
        bytes: Uint8List.fromList(utf8.encode('cold starts only')),
      ),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.tap(find.byTooltip('Attach a text file'));
    await tester.pumpAndSettle();

    expect(composer.attachments.single.name, 'notes.txt');
    // The chip names the file and its size, and carries the control that
    // takes it off.
    expect(find.textContaining('notes.txt'), findsOneWidget);
    expect(find.byTooltip('Remove notes.txt · 16 B'), findsOneWidget);

    await tester.tap(find.byTooltip('Remove notes.txt · 16 B'));
    await tester.pumpAndSettle();
    expect(composer.attachments, isEmpty);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a binary file is refused in the composer', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(
      view,
      chosen: (name: 'blob.bin', bytes: Uint8List.fromList([1, 0, 2])),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.tap(find.byTooltip('Attach a text file'));
    await tester.pumpAndSettle();

    expect(composer.attachments, isEmpty);
    expect(find.text(ComposerModel.notTextWords), findsOneWidget);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('the composer has no microphone', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    // Dictation is the system's, not a button of ours: a control that does
    // nothing is worse than none.
    expect(find.byTooltip('Dictate: not in this phase'), findsNothing);
    expect(find.byIcon(Glyphs.mic), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });
}

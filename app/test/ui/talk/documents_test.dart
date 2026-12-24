import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/talk_screens.dart';
import '../../support/talk_script.dart';
import 'support.dart';

const _paragraph = 'Sharing history between accounts.';

Finder get _panel => find.byType(DocumentPanel);

Future<void> _tapText(WidgetTester t, String words) async {
  final found = find.textContaining(words, findRichText: true).first;
  await t.ensureVisible(found);
  await t.pump();
  await t.tap(found);
  await settle(t);
}

Future<void> _comment(WidgetTester t, String on, String words) async {
  await _tapText(t, on);
  await t.enterText(
    find.descendant(of: _panel, matching: find.byType(EditableText)),
    words,
  );
  await t.pump();
  await _tapText(t, 'Add comment');
}

void main() {
  testWidgets('the panel stands beside the talk, the spec and a tab a plan', (
    t,
  ) async {
    await pumpThread(t, TalkScript());

    expect(_panel, findsOneWidget);
    final tabs = t.widget<DocumentPanel>(_panel).tabs;
    expect(tabs.map((tab) => tab.label), [
      'Spec',
      '1 Accounts',
      '2 Sign-in',
      '3 Switcher',
    ]);
    expect(t.getTopLeft(_panel).dx, greaterThan(700));
  });

  testWidgets('a thread with no document has no panel', (t) async {
    await pumpThread(t, TalkScript(thread: talkThreads.first));

    expect(_panel, findsNothing);
  });

  testWidgets('closed, the panel stays closed until it is opened again', (
    t,
  ) async {
    final preferences = <String, String>{};
    await pumpThread(t, TalkScript(), preferences: preferences);

    await t.tap(
      find.byWidgetPredicate(
        (w) => w is IconBtn && w.tooltip == 'Close the documents',
      ),
    );
    await settle(t);
    expect(_panel, findsNothing);

    await t.pumpWidget(const SizedBox.shrink());
    await pumpThread(t, TalkScript(), preferences: preferences);
    expect(_panel, findsNothing);

    await t.tap(find.text('Spec and 3 plans'));
    await settle(t);
    expect(_panel, findsOneWidget);
  });

  testWidgets('a narrow window has a row that opens the documents page', (
    t,
  ) async {
    final opened = await pumpThread(t, TalkScript(), width: 390, height: 844);
    expect(_panel, findsNothing);

    await t.tap(find.text('Spec and 3 plans'));

    expect(opened, [
      const Place.talk(host: 'local', id: 't-1', documents: true),
    ]);
  });

  testWidgets('the documents page holds the panel and no message box', (
    t,
  ) async {
    await pumpThread(t, TalkScript(), width: 390, height: 844, documents: true);

    expect(_panel, findsOneWidget);
    expect(find.byType(Composer), findsNothing);
  });

  testWidgets('a comment waits in the message box and goes with the next '
      'message', (t) async {
    final script = TalkScript();
    await pumpThread(t, script);

    await _comment(t, _paragraph, 'Say why.');
    expect(t.widget<Composer>(find.byType(Composer)).quotes, hasLength(1));

    await t.enterText(
      find.descendant(
        of: find.byType(Composer),
        matching: find.byType(EditableText),
      ),
      'One thing.',
    );
    await t.testTextInput.receiveAction(TextInputAction.done);
    await settle(t);

    final text = (script.sent.single.body! as PromptRequest).text;
    expect(text, startsWith('On the spec:\n> $_paragraph\nSay why.'));
    expect(text, endsWith('One thing.'));
    expect(t.widget<Composer>(find.byType(Composer)).quotes, isEmpty);
    // It stays on the words it is about.
    expect(find.text('Say why.'), findsOneWidget);
  });

  testWidgets('a resolved comment leaves the text and the box', (t) async {
    await pumpThread(t, TalkScript());
    await _comment(t, _paragraph, 'Say why.');

    await t.tap(
      find.byWidgetPredicate(
        (w) => w is IconBtn && w.tooltip == 'Resolve this comment',
      ),
    );
    await settle(t);

    expect(find.text('Say why.'), findsNothing);
    expect(t.widget<Composer>(find.byType(Composer)).quotes, isEmpty);
  });

  testWidgets('a comment is still there after the thread is left', (t) async {
    final preferences = <String, String>{};
    await pumpThread(t, TalkScript(), preferences: preferences);
    await _comment(t, _paragraph, 'Say why.');

    await t.pumpWidget(const SizedBox.shrink());
    await pumpThread(t, TalkScript(), preferences: preferences);

    expect(t.widget<Composer>(find.byType(Composer)).quotes, hasLength(1));
  });

  testWidgets('a paragraph is commented on with the keyboard alone', (t) async {
    await pumpThread(t, TalkScript());
    Focus.of(
      t.element(find.textContaining(_paragraph, findRichText: true).first),
    ).requestFocus();
    await t.pump();

    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await settle(t);
    await t.enterText(
      find.descendant(of: _panel, matching: find.byType(EditableText)),
      'From the keys.',
    );
    await t.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await t.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
    await settle(t);

    expect(find.text('From the keys.'), findsWidgets);
    expect(t.widget<Composer>(find.byType(Composer)).quotes, hasLength(1));
  });

  testWidgets('an earlier version can be read, and the newest again', (
    t,
  ) async {
    await pumpThread(t, TalkScript());
    await t.tap(find.text('2 Sign-in'));
    await settle(t);
    expect(
      find.textContaining('remember it was used last', findRichText: true),
      findsOneWidget,
    );

    await t.tap(
      find.byWidgetPredicate(
        (w) => w is IconBtn && w.tooltip == 'Earlier version',
      ),
    );
    await settle(t);
    expect(find.text('Version 1 of 2, an earlier one'), findsOneWidget);
    expect(
      find.textContaining('remember it was used last', findRichText: true),
      findsNothing,
    );

    await t.tap(find.text('Newest'));
    await settle(t);
    expect(find.text('Version 2 of 2'), findsOneWidget);
  });

  testWidgets('the line that says a turn saved opens there, marked', (t) async {
    await pumpThread(t, TalkScript());

    await t.tap(find.textContaining('Updated the spec and plan 2'));
    await settle(t);

    final panel = t.widget<DocumentPanel>(_panel);
    expect(panel.tabs[panel.index].label, '2 Sign-in');
    expect(panel.blocks.where((b) => b.changed), isNotEmpty);
    expect(find.text('Changed'), findsWidgets);
  });
}

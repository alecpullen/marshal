import 'dart:async';

import 'package:flutter/services.dart';

import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/thread_press.dart';

import '../../support/review_screens.dart';

import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/talk_screens.dart';
import '../../support/talk_script.dart';
import 'support.dart';

const _start = 'Approve and start';

Thread _with(
  ThreadReadyState state, {
  String fingerprint = 'f-1',
  String id = 'card-1',
  ThreadReadyPress? press,
  List<String>? changed,
}) => talkReadyThread(
  talkCard(
    state,
    fingerprint: fingerprint,
    id: id,
    press: press,
    changed: changed,
  ),
);

class _Silent extends TalkFixtureStore {
  @override
  List<HostView> get hosts => [
    HostView(
      name: 'local',
      kind: HostKind.local,
      reach: HostReach.unreachable,
      lastContact: talkNow,
    ),
  ];
}

void main() {
  testWidgets('a card of several plans says who does each', (t) async {
    final script = TalkScript(
      thread: talkReadyThread(
        talkCard(ThreadReadyState.threadReadyOpen, crew: reviewCrew),
      ),
    );
    await pumpThread(t, script);

    expect(
      find.text('By priority builds, By priority reviews'),
      findsNWidgets(3),
    );
    await t.tap(find.text('Who does it').first);
    await settle(t);

    expect(find.text('Change'), findsNWidgets(2));
    // Looking at them sends nothing.
    expect(script.sent, isEmpty);
  });

  test('choosing who does a plan sends the card it was chosen on', () async {
    final card = talkCard(
      ThreadReadyState.threadReadyOpen,
      fingerprint: 'shown',
      crew: reviewCrew,
    );
    final script = TalkScript(thread: talkReadyThread(card));
    final press = ThreadPress(
      host: 'local',
      threadId: 't-1',
      clientFor: () => script.client('local'),
      threads: script.threads,
    );
    addTearDown(press.dispose);

    await press.chooseCrew(
      card,
      'k1',
      const FactoryCrewCommand(implementer: FactoryCrewPick(pool: 'Night')),
    );

    expect(script.sent.single.path, '/api/threads/t-1/ready/card-1/crew');
    expect(jsonDecode(jsonEncode(script.sent.single.body)), {
      'key': 'k1',
      'fingerprint': 'shown',
      'crew': {
        'implementer': {'pool': 'Night'},
      },
    });
    // The card that comes back is the person's own change, not news.
    expect(press.takeOwnChange(), isTrue);
    expect(press.takeOwnChange(), isFalse);
  });

  testWidgets('a press sends the fingerprint of the card on screen', (t) async {
    final script = TalkScript(
      thread: _with(
        ThreadReadyState.threadReadyOpen,
        fingerprint: 'shown',
        id: 'card-9',
      ),
    );
    await pumpThread(t, script);

    await t.tap(find.text(_start));
    await settle(t);

    expect(script.presses, [
      {'press': 'start', 'fingerprint': 'shown'},
    ]);
    expect(script.sent.single.path, '/api/threads/t-1/ready/card-9/press');
  });

  testWidgets('Submit as drafts presses drafts', (t) async {
    final script = TalkScript();
    await pumpThread(t, script);

    await t.tap(find.text('Submit as drafts'));
    await settle(t);

    expect(script.presses.single['press'], 'drafts');
  });

  testWidgets('a double click sends one request', (t) async {
    final script = TalkScript()..gate = Completer<void>();
    await pumpThread(t, script);
    final at = t.getCenter(find.text(_start));

    await t.tapAt(at);
    await t.tapAt(at);
    await t.pump();
    await t.tapAt(at);
    await t.pump();

    expect(script.presses, hasLength(1));
    expect(find.text('Starting…'), findsOneWidget);
    expect(find.text(_start), findsNothing);
    script.gate!.complete();
    await settle(t);
    expect(script.presses, hasLength(1));
  });

  testWidgets('a held key presses once', (t) async {
    final script = TalkScript()..gate = Completer<void>();
    await pumpThread(t, script);
    Focus.of(t.element(find.text(_start))).requestFocus();
    await t.pump();

    await t.sendKeyDownEvent(LogicalKeyboardKey.enter);
    await t.sendKeyRepeatEvent(LogicalKeyboardKey.enter);
    await t.sendKeyRepeatEvent(LogicalKeyboardKey.enter);
    await t.sendKeyUpEvent(LogicalKeyboardKey.enter);
    await t.pump();

    expect(script.presses, hasLength(1));
    script.gate!.complete();
    await settle(t);
  });

  testWidgets('nothing on the card has the keyboard by itself', (t) async {
    final script = TalkScript();
    await pumpThread(t, script);

    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await t.sendKeyEvent(LogicalKeyboardKey.space);
    await settle(t);

    expect(script.presses, isEmpty);
  });

  testWidgets('Enter in the message box never presses the card', (t) async {
    final script = TalkScript();
    await pumpThread(t, script);
    await t.enterText(find.byType(EditableText), 'go ahead');
    await t.pump();

    // The key, and what a platform reports for it.
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await t.testTextInput.receiveAction(TextInputAction.done);
    await settle(t);
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await settle(t);

    expect(script.presses, isEmpty);
    expect(script.sent.map((r) => r.path), ['/api/threads/t-1/messages']);
  });

  testWidgets('a card ignores presses just after it appears', (t) async {
    final script = TalkScript();
    await pumpThread(t, script);
    script.change(_with(ThreadReadyState.threadReadyOpen, fingerprint: 'f-2'));
    await t.pump();
    await t.pump(const Duration(milliseconds: 10));

    await t.tap(find.text(_start));
    await t.pump();
    expect(script.presses, isEmpty);

    await settle(t);
    await t.tap(find.text(_start));
    await settle(t);
    expect(script.presses.single['fingerprint'], 'f-2');
  });

  testWidgets('a card that changed while being read is shown, not pressed', (
    t,
  ) async {
    final script = TalkScript();
    await pumpThread(t, script);

    script.change(_with(ThreadReadyState.threadReadyOpen, fingerprint: 'f-2'));
    await settle(t);

    expect(script.presses, isEmpty);
    expect(
      find.textContaining('are new since you last looked'),
      findsOneWidget,
    );
  });

  testWidgets('a refused press shows the new card and waits for a person', (
    t,
  ) async {
    final script = TalkScript()
      ..status = 409
      ..error = 'changed'
      ..after = _with(ThreadReadyState.threadReadyOpen, fingerprint: 'f-2');
    await pumpThread(t, script);

    await t.tap(find.text(_start));
    await settle(t);
    await t.pump(const Duration(seconds: 5));

    expect(script.presses, hasLength(1));
    expect(find.textContaining('Nothing was submitted'), findsOneWidget);
    script.status = 200;
    await t.tap(find.text(_start));
    await settle(t);
    expect([for (final p in script.presses) p['fingerprint']], ['f-1', 'f-2']);
  });

  testWidgets('a lost answer reads the card again and sends nothing', (
    t,
  ) async {
    final script = TalkScript()
      ..status = null
      ..after = _with(
        ThreadReadyState.threadReadyDone,
        press: ThreadReadyPress.threadPressStart,
      );
    await pumpThread(t, script);
    final reads = script.reads;

    await t.tap(find.text(_start));
    await settle(t);
    await t.pump(const Duration(seconds: 5));

    expect(script.presses, hasLength(1));
    expect(script.reads, reads + 1);
    expect(find.text('Started 3 items'), findsOneWidget);
    expect(find.textContaining('The answer was lost'), findsOneWidget);
  });

  testWidgets('a card that cannot be read again offers only Check again', (
    t,
  ) async {
    final script = TalkScript()
      ..status = null
      ..unreadable = true;
    await pumpThread(t, script);

    await t.tap(find.text(_start));
    await settle(t);

    expect(find.text(_start), findsNothing);
    expect(find.text('Submit as drafts'), findsNothing);
    expect(find.text('Keep talking'), findsNothing);

    script.unreadable = false;
    await t.tap(find.text('Check again'));
    await settle(t);
    expect(script.presses, hasLength(1));
    expect(find.text(_start), findsOneWidget);
  });

  testWidgets('a host that is not answering takes no press', (t) async {
    final script = TalkScript();
    await pumpThread(t, script, store: _Silent());

    expect(find.text('3 plans ready'), findsOneWidget);
    expect(find.text(_start), findsNothing);
    expect(find.textContaining('nothing can be pressed'), findsOneWidget);
  });

  testWidgets('an open card says the order, the check and three choices', (
    t,
  ) async {
    await pumpThread(t, TalkScript());

    expect(find.text('3 plans ready'), findsOneWidget);
    expect(
      find.textContaining('Accounts, Sign-in, then Switcher.'),
      findsOneWidget,
    );
    expect(
      find.text('Sign-in could not be checked against the code.'),
      findsOneWidget,
    );
    expect(find.text(_start), findsOneWidget);
    expect(find.text('Submit as drafts'), findsOneWidget);
    expect(find.text('Keep talking'), findsOneWidget);
  });

  testWidgets('a changed card says what moved and offers only a way out', (
    t,
  ) async {
    await pumpThread(
      t,
      TalkScript(thread: _with(ThreadReadyState.threadReadyChanged)),
    );

    expect(find.text('The plans changed'), findsOneWidget);
    expect(find.textContaining('plan 2 (Sign-in)'), findsOneWidget);
    expect(find.text(_start), findsNothing);
    expect(find.text('Submit as drafts'), findsNothing);
    expect(find.text('Keep talking'), findsOneWidget);
  });

  testWidgets('a changed card can be put away', (t) async {
    final script = TalkScript(
      thread: _with(ThreadReadyState.threadReadyChanged),
    )..after = talkReadyThread(null);
    await pumpThread(t, script);

    await t.tap(find.text('Keep talking'));
    await settle(t);

    expect(script.presses, isEmpty);
    expect(script.sent.single.path, '/api/threads/t-1/ready/card-1/close');
  });

  testWidgets('a partial card can be put away', (t) async {
    final script = TalkScript(
      thread: _with(ThreadReadyState.threadReadyPartial),
    )..after = talkReadyThread(null);
    await pumpThread(t, script);

    await t.tap(find.text('Put the rest away'));
    await settle(t);

    expect(script.presses, isEmpty);
    expect(script.sent.single.path, '/api/threads/t-1/ready/card-1/close');
  });

  testWidgets('a partial card says what is left, and finishes with the same '
      'press', (t) async {
    final script = TalkScript(
      thread: _with(ThreadReadyState.threadReadyPartial),
    );
    await pumpThread(t, script);

    expect(find.text('1 of 3 plans started'), findsOneWidget);
    expect(find.text('Sign-in: The queue is full.'), findsOneWidget);
    await t.tap(find.text('Start the rest'));
    await settle(t);
    expect(script.presses, [
      {'press': 'start', 'fingerprint': 'f-1'},
    ]);
  });

  testWidgets('a partial card under moved settings cannot start the rest', (
    t,
  ) async {
    await pumpThread(
      t,
      TalkScript(
        thread: _with(
          ThreadReadyState.threadReadyPartial,
          changed: ['settings'],
        ),
      ),
    );

    expect(find.text('Start the rest'), findsNothing);
    expect(find.textContaining('Work page'), findsOneWidget);
    expect(find.text('Put the rest away'), findsOneWidget);
  });

  testWidgets('a done card says what was made and offers nothing', (t) async {
    await pumpThread(
      t,
      TalkScript(
        thread: _with(
          ThreadReadyState.threadReadyDone,
          press: ThreadReadyPress.threadPressDrafts,
        ),
      ),
    );

    expect(find.text('Created 3 drafts'), findsOneWidget);
    expect(find.text(_start), findsNothing);
  });

  testWidgets('a closed card says nothing was submitted', (t) async {
    await pumpThread(
      t,
      TalkScript(thread: _with(ThreadReadyState.threadReadyClosed)),
    );

    expect(find.text('Plans put away'), findsOneWidget);
    expect(find.text(_start), findsNothing);
  });

  testWidgets('Keep talking puts the card away and takes the keyboard to the '
      'box', (t) async {
    final script = TalkScript()..after = talkReadyThread(null);
    await pumpThread(t, script);

    await t.tap(find.text('Keep talking'));
    await settle(t);

    expect(script.sent.single.path, '/api/threads/t-1/ready/card-1/close');
    expect(find.byType(PlansCard), findsNothing);
    final box = t.widget<EditableText>(find.byType(EditableText));
    expect(box.focusNode.hasFocus, isTrue);
  });
}

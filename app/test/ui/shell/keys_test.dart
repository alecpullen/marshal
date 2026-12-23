import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';
import 'package:marshal_app/src/ui/places/work_place.dart';
import 'package:marshal_app/src/ui/shell/keys.dart';
import 'package:marshal_app/src/ui/shell/sidebar.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';

/// The shell's keys (F9 decision 6, Studio redesign D5, R7): `⌘N` starts work
/// from anywhere, `⌘1` opens Now, `⌘2` opens Work, `⌘K` opens the command
/// palette, and none of `⌘N`/`⌘2` fires while a composer has the keyboard. The
/// key table is also checked on its own, so renaming a place's visible words
/// can never quietly move a shortcut.
StackSnapshot _snapshot() => const StackSnapshot(
  sessionID: 'a-1',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Start here.'),
    ),
  ],
);

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  /// Lets an answer's real round trip run: a pump advances the widget-side
  /// futures, and the delay gives the in-process bridge its time.
  Future<void> settleIo(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  /// A studio over one host with one project, which is what a new-work dialog
  /// needs to belong to.
  Future<ModelFixture> fixtureWithProject(WidgetTester tester) async {
    final started = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [
            agent(id: 'a-1', project: '/home/u/marshal', name: 'The thread'),
          ],
        ),
      ], now: now),
    );
    final fixture = started!;
    await tester.runAsync(() => fixture.refresh());
    return fixture;
  }

  Future<void> sendMeta(WidgetTester tester, LogicalKeyboardKey key) async {
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(key);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump(const Duration(milliseconds: 400));
  }

  testWidgets('⌘N opens the new-work dialog from the Overview', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/prompts/recent',
        const FakeReply(200, body: '{"prompts":[]}'),
      )
      ..reply('GET', '/api/recipes', const FakeReply(200, body: '[]'));
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            newWorkFor: (host, root) => NewWorkModel.forProject(
              project('/home/u/marshal'),
              fixture.clientFor('local'),
              host: 'local',
            ),
          ),
          initialPlace: const Place.floor(),
        ),
      ),
    );
    await settleIo(tester);

    await sendMeta(tester, LogicalKeyboardKey.keyN);

    // The dialog starts in the first project the fleet lists, and its Project
    // chip offers the rest.
    expect(find.text('Start a new agent'), findsOneWidget);
  });

  testWidgets('⌘1 opens Now', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(store: fixture.store, inbox: inboxModel),
          initialPlace: const Place.floor(),
        ),
      ),
    );
    await settleIo(tester);
    expect(find.byType(NowPlace), findsNothing);

    await sendMeta(tester, LogicalKeyboardKey.digit1);

    expect(find.byType(NowPlace), findsOneWidget);
    expect(tester.widget<NowPlace>(find.byType(NowPlace)).showNeeds, isFalse);
  });

  testWidgets('⌘2 opens Work', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(store: fixture.store, inbox: inboxModel),
          initialPlace: const Place.now(),
        ),
      ),
    );
    await settleIo(tester);
    expect(find.byType(NowPlace), findsOneWidget);
    expect(find.byType(WorkPlace), findsNothing);

    await sendMeta(tester, LogicalKeyboardKey.digit2);
    await tester.pump(const Duration(milliseconds: 400));
    await tester.pump();

    expect(find.byType(WorkPlace), findsOneWidget);
    expect(find.byType(NowPlace), findsNothing);
  });

  testWidgets('⌘N does nothing while a composer has focus', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            threadStore: (thread) => StackStore.seeded(_snapshot()),
            composerFor: (thread, view) => ComposerModel(
              prompt: (text) async {},
              steer: (text) async {},
              cancel: () async {},
              setMode: (mode) async {},
              access: () async => const AccessState(
                mode: 'act',
                auto: false,
                system: false,
                revision: 1,
              ),
              view: view,
            ),
            newWorkFor: (host, root) => NewWorkModel.forProject(
              project('/home/u/marshal'),
              fixture.clientFor('local'),
              host: 'local',
            ),
          ),
          initialPlace: const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
        ),
      ),
    );
    await settleIo(tester);

    // The composer's field takes the keyboard: a `⌘N` typed into it is text,
    // not a key press.
    await tester.tap(
      find.descendant(
        of: find.byType(ThreadComposer),
        matching: find.byType(EditableText),
      ),
    );
    await tester.pump();
    await sendMeta(tester, LogicalKeyboardKey.keyN);

    expect(find.text('Start a new agent'), findsNothing);
  });

  testWidgets('New in the bar opens with the composer focused', (tester) async {
    tester.view.physicalSize = const Size(600, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/prompts/recent',
        const FakeReply(200, body: '{"prompts":[]}'),
      )
      ..reply('GET', '/api/recipes', const FakeReply(200, body: '[]'));
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            threadStore: (thread) => StackStore.seeded(_snapshot()),
            composerFor: (thread, view) => ComposerModel(
              prompt: (text) async {},
              steer: (text) async {},
              cancel: () async {},
              setMode: (mode) async {},
              access: () async => const AccessState(
                mode: 'act',
                auto: false,
                system: false,
                revision: 1,
              ),
              view: view,
            ),
            newWorkFor: (host, root) => NewWorkModel.forProject(
              project('/home/u/marshal'),
              fixture.clientFor('local'),
              host: 'local',
            ),
          ),
          initialPlace: const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
        ),
      ),
    );
    await settleIo(tester);

    // A tap does not take the keyboard from the composer (kit/Press), so the
    // bar's plus arrives while the field still holds it: the button opens
    // the dialog anyway, and only `⌘N` is guarded.
    await tester.tap(
      find.descendant(
        of: find.byType(ThreadComposer),
        matching: find.byType(EditableText),
      ),
    );
    await tester.pump();
    await tester.tap(
      find.descendant(of: find.byType(TopBar), matching: find.byTooltip('New')),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    expect(find.text('Start a new agent'), findsOneWidget);
  });

  testWidgets("a thread's New opens with the composer focused", (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/prompts/recent',
        const FakeReply(200, body: '{"prompts":[]}'),
      )
      ..reply('GET', '/api/recipes', const FakeReply(200, body: '[]'));
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            // An empty transcript is where the thread's own New control lives:
            // its empty-state action must open the dialog even while a composer
            // holds the keyboard. Only the thread's `⌘N` is guarded.
            threadStore: (thread) => StackStore.seeded(
              const StackSnapshot(
                sessionID: 'a-1',
                rev: 1,
                roots: [],
                nodes: [],
              ),
            ),
            composerFor: (thread, view) => ComposerModel(
              prompt: (text) async {},
              steer: (text) async {},
              cancel: () async {},
              setMode: (mode) async {},
              access: () async => const AccessState(
                mode: 'act',
                auto: false,
                system: false,
                revision: 1,
              ),
              view: view,
            ),
            newWorkFor: (host, root) => NewWorkModel.forProject(
              project('/home/u/marshal'),
              fixture.clientFor('local'),
              host: 'local',
            ),
          ),
          initialPlace: const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
        ),
      ),
    );
    await settleIo(tester);

    await tester.tap(
      find.descendant(
        of: find.byType(ThreadComposer),
        matching: find.byType(EditableText),
      ),
    );
    await tester.pump();
    await tester.tap(find.text('Start an agent'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    expect(find.text('Start a new agent'), findsOneWidget);
  });

  testWidgets('⌘2 does nothing while a composer has focus', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            threadStore: (thread) => StackStore.seeded(_snapshot()),
            composerFor: (thread, view) => ComposerModel(
              prompt: (text) async {},
              steer: (text) async {},
              cancel: () async {},
              setMode: (mode) async {},
              access: () async => const AccessState(
                mode: 'act',
                auto: false,
                system: false,
                revision: 1,
              ),
              view: view,
            ),
          ),
          initialPlace: const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
        ),
      ),
    );
    await settleIo(tester);

    // `⌘2` typed into a focused composer belongs to the field, not to the
    // shell: the thread stays on screen instead of navigating to Work
    // mid-sentence.
    await tester.tap(
      find.descendant(
        of: find.byType(ThreadComposer),
        matching: find.byType(EditableText),
      ),
    );
    await tester.pump();
    await sendMeta(tester, LogicalKeyboardKey.digit2);

    expect(find.byType(NowPlace), findsNothing);
    expect(find.byType(WorkPlace), findsNothing);
    expect(find.byType(ThreadComposer), findsOneWidget);
  });

  testWidgets('⌘K opens the palette and escape closes it', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(store: fixture.store, inbox: inboxModel),
          initialPlace: const Place.floor(),
        ),
      ),
    );
    await settleIo(tester);
    expect(find.byType(CommandPalette), findsNothing);

    await sendMeta(tester, LogicalKeyboardKey.keyK);

    expect(find.byType(CommandPalette), findsOneWidget);
    // The palette lists places and the two commands, and the list's own field
    // holds the keyboard.
    expect(find.text('Now'), findsWidgets);
    final field = find.descendant(
      of: find.byType(CommandPalette),
      matching: find.byType(EditableText),
    );
    expect(tester.widget<EditableText>(field).focusNode.hasFocus, isTrue);

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();

    expect(find.byType(CommandPalette), findsNothing);
  });

  testWidgets('⌘K from the composer keeps draft, and escape returns focus', (
    tester,
  ) async {
    // At or above Layout.medium the search is in the labelled sidebar; below
    // it the sidebar is the rail and holds no search (D8).
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            threadStore: (thread) => StackStore.seeded(_snapshot()),
            composerFor: (thread, view) => ComposerModel(
              prompt: (text) async {},
              steer: (text) async {},
              cancel: () async {},
              setMode: (mode) async {},
              access: () async => const AccessState(
                mode: 'act',
                auto: false,
                system: false,
                revision: 1,
              ),
              view: view,
            ),
          ),
          initialPlace: const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
        ),
      ),
    );
    await settleIo(tester);

    final composer = find.descendant(
      of: find.byType(ThreadComposer),
      matching: find.byType(EditableText),
    );
    await tester.tap(composer);
    await tester.pump();
    await tester.enterText(composer, 'half a thought');
    await tester.pump();
    expect(tester.widget<EditableText>(composer).focusNode.hasFocus, isTrue);

    await sendMeta(tester, LogicalKeyboardKey.keyK);
    await tester.pump();

    // `⌘K` never navigates away from the thread and preserves the draft: the
    // palette opens over it, with its own field focused.
    expect(find.byType(CommandPalette), findsOneWidget);
    expect(find.byType(ThreadComposer), findsOneWidget);
    expect(find.text('half a thought'), findsOneWidget);
    final paletteField = find.descendant(
      of: find.byType(CommandPalette),
      matching: find.byType(EditableText),
    );
    expect(
      tester.widget<EditableText>(paletteField).focusNode.hasFocus,
      isTrue,
    );

    // Escape closes the palette and gives the keyboard back to the composer.
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    await tester.pump();
    expect(find.byType(CommandPalette), findsNothing);
    expect(tester.widget<EditableText>(composer).focusNode.hasFocus, isTrue);
  });

  testWidgets('opening a thread reads its access', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);
    // The session committed auto, which only a read of the access route
    // reports: the chip names it.
    fixture.bridges['local']!.reply(
      'GET',
      '/api/sessions/a-1/access',
      const FakeReply(
        200,
        body:
            '{"mode":"act","auto":true,"system_access":false,'
            '"access_revision":1}',
      ),
    );

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            threadStore: (thread) => StackStore.seeded(_snapshot()),
            composerFor: (thread, view) => ComposerModel.forSession(
              fixture.clientFor(thread.host),
              thread.id,
              view: view,
            ),
          ),
          initialPlace: const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
        ),
      ),
    );
    await settleIo(tester);

    final reads = [
      for (final request in fixture.requests('local'))
        if (request.method == 'GET' &&
            request.uri == '/api/sessions/a-1/access')
          request.uri,
    ];
    expect(reads, hasLength(1), reason: 'the composer reads access once');
    // The chip names what the read reported.
    await settleIo(tester);
    expect(find.text('Act · Auto'), findsOneWidget);
  });

  test('the shortcuts keep their destinations', () {
    // Studio redesign D5 and R7: ⌘1 opens Now, ⌘2 opens Work, ⌘3 opens Pull
    // requests, and ⌘K opens the command palette; the intents are the ones
    // the shell answers (f9-parity decision 6, FF-5).
    expect(
      shellShortcuts[const SingleActivator(
        LogicalKeyboardKey.digit1,
        meta: true,
      )],
      isA<GoNowIntent>(),
    );
    expect(
      shellShortcuts[const SingleActivator(
        LogicalKeyboardKey.digit2,
        meta: true,
      )],
      isA<GoFloorIntent>(),
    );
    expect(
      shellShortcuts[const SingleActivator(
        LogicalKeyboardKey.digit3,
        meta: true,
      )],
      isA<GoPullsIntent>(),
    );
    expect(
      shellShortcuts[const SingleActivator(
        LogicalKeyboardKey.keyK,
        meta: true,
      )],
      isA<OpenPaletteIntent>(),
    );
  });

  testWidgets('an old Inbox link opens Needs you in Now', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    // The link written before the rename still parses (Studio redesign D4):
    // `Place.inbox()` opens Now with needs shown, and Now is the row it
    // lights.
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(store: fixture.store, inbox: inboxModel),
          initialPlace: const Place.inbox(),
        ),
      ),
    );
    await settleIo(tester);

    expect(find.byType(NowPlace), findsOneWidget);
    expect(tester.widget<NowPlace>(find.byType(NowPlace)).showNeeds, isTrue);
    expect(
      tester
          .widget<NavPanel>(find.byType(NavPanel))
          .items
          .where((item) => item.active)
          .map((item) => item.label),
      ['Now'],
    );
    // No row and no title still says the old word.
    expect(find.text('Inbox'), findsNothing);
  });

  testWidgets('the narrow navigation keeps the fleet screens reachable', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(390, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithProject(tester);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(store: fixture.store, inbox: inboxModel),
          initialPlace: const Place.now(),
        ),
      ),
    );
    await settleIo(tester);

    // Below 760 the navigation is behind the app bar's button, and the fleet
    // screens are all in it.
    await tester.tap(find.byTooltip('Projects and threads').first);
    await tester.pump();
    for (final label in ['Now', 'Pull requests']) {
      expect(
        find.descendant(of: find.byType(Sidebar), matching: find.text(label)),
        findsOneWidget,
        reason: '$label is one tap away in the narrow navigation',
      );
    }

    // Choosing it closes the panel and opens the place.
    await tester.tap(
      find.descendant(
        of: find.byType(Sidebar),
        matching: find.text('Pull requests'),
      ),
    );
    await tester.pump();
    expect(find.byType(NowPlace), findsNothing);
    expect(find.byType(Sidebar), findsNothing);
  });
}

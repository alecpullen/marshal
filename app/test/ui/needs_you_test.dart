import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostReach;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/search_popover.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../model/support.dart';
import '../support/fake_services.dart';
import '../support/studio_app.dart';

/// What needs a person, and what each row about a work item is called, read
/// through the real stores by the production Studio: a paused item, one ready
/// to merge, a stopped one, a question on an item and an approval about none.
/// Fixtures that hand a screen its titles cannot show either.
void main() {
  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump(const Duration(milliseconds: 500));
  }

  FactoryItemStatus status(
    String id, {
    String? waitingOn,
    String? cause,
    List<String>? actions,
  }) => FactoryItemStatus(
    itemID: id,
    waitingOn: waitingOn,
    cause: cause,
    actions: actions,
    waitingSince: '2026-11-17T09:00:00Z',
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '',
  );

  FactoryDecision decision(
    String id,
    String kind, {
    String question = '',
    String reason = '',
    List<FactoryChoice>? choices,
  }) => FactoryDecision(
    id: id,
    kind: kind,
    question: question,
    reason: reason,
    effectID: 'effect-1',
    createdAt: '2026-11-17T09:00:00Z',
    choices: choices,
  );

  const question = 'Should the capture branch keep the old shim?';

  Future<({ModelFixture fixture, InboxModel inbox, FactoryStore factory})> pump(
    WidgetTester tester, {
    required double width,
    Place place = const Place.now(),
  }) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final items = [
      factoryItem(
        id: 'wo-shim',
        title: 'Restack the capture branch',
        state: 'needs_input',
        decision: decision(
          'dec-shim',
          'question',
          question: question,
          choices: const [
            FactoryChoice(label: 'Drop it'),
            FactoryChoice(label: 'Keep the shim'),
          ],
        ),
      ),
      factoryItem(
        id: 'wo-rebase',
        title: 'Restack after the rebase',
        state: 'needs_input',
        decision: decision(
          'dec-rebase',
          'restack_conflict',
          reason: 'main moved 3 commits',
        ),
      ),
      factoryItem(
        id: 'wo-ready',
        title: 'Worker rack handoff',
        state: 'ready',
        prs: [factoryPR(number: 104)],
      ),
      factoryItem(
        id: 'wo-paused',
        title: 'Paused for the freeze',
        state: 'stopped',
      ),
    ];
    const pending = PendingRequest(
      kind: PendingKind.pendingApproval,
      id: 'req-1',
      params: {
        'toolCall': {'title': 'git push'},
      },
    );
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [
            agent(
              id: 'a-push',
              name: 'Quiet capture',
              status: AgentState.agentAwaitingApproval,
              pending: pending,
            ),
          ],
          queue: [
            InboxItem(
              kind: InboxItemKind.inboxItemAgent,
              agentID: 'a-push',
              at: '2026-11-17T11:00:00Z',
            ),
          ],
          factoryItems: items,
          factoryStatuses: {
            'wo-shim': status('wo-shim', waitingOn: 'person'),
            'wo-rebase': status(
              'wo-rebase',
              waitingOn: 'person',
              cause: 'restack_conflict',
            ),
            'wo-ready': status('wo-ready', waitingOn: 'person'),
            'wo-paused': status(
              'wo-paused',
              actions: const ['resume', 'close'],
            ),
          },
        ),
      ], now: DateTime.utc(2026, 11, 17, 12)),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(inbox.dispose);
    for (final item in items) {
      fixture.servePost(
        'local',
        '/api/factory/items/${item.id}/commands',
        item.toJson(),
      );
    }
    await tester.pumpWidget(
      studioRouted(
        services: fakeServices(
          store: fixture.store,
          inbox: inbox,
          factory: factory,
        ),
        initialPlace: place,
      ),
    );
    await settle(tester);
    await tester.runAsync(() async {
      await eventually(
        () => fixture.requests('local').any((r) => r.uri == '/api/events'),
      );
      fixture.frames['local']!.write(': hb\n\n');
      await eventually(() => fixture.store.reach('local') == HostReach.live);
    });
    await settle(tester);
    return (fixture: fixture, inbox: inbox, factory: factory);
  }

  /// Every row's title and sentence, in the order drawn.
  List<(String, String)> rows(WidgetTester tester) => [
    for (final row in tester.widgetList<WorkRow>(find.byType(WorkRow)))
      (row.title, row.sentence),
  ];

  for (final width in [1440.0, 390.0]) {
    group('at $width', () {
      testWidgets('rows are named by their item, and paused and ready items '
          'need nobody', (tester) async {
        final wired = await pump(tester, width: width);
        final drawn = rows(tester);
        final titles = [for (final (title, _) in drawn) title];

        // Needs you: the question and the approval. Then Stopped, then Ready
        // to merge. The paused item is nowhere on Now.
        expect(titles, hasLength(4));
        expect(drawn[0], ('Restack the capture branch', question));
        // An ask about no work item keeps its own title.
        expect(titles[1], 'Approval required');
        expect(titles[2], 'Restack after the rebase');
        expect(titles[3], 'Worker rack handoff');
        expect(titles, isNot(contains('Paused for the freeze')));
        expect(titles, isNot(contains('The work is paused')));
        expect(titles, isNot(contains('The work is ready to finish')));

        // Every count says two.
        final said = find
            .byType(Text)
            .evaluate()
            .map((element) {
              final text = element.widget as Text;
              return text.data ?? text.textSpan?.toPlainText() ?? '';
            })
            .join(' ');
        expect(said, contains('2 need you'));
        expect(said, contains('1 stopped'));
        expect(said, contains('1 ready to merge'));
        if (width < Layout.narrow) {
          final bar = tester.widget<TabBarBottom>(find.byType(TabBarBottom));
          expect(bar.tabs.first.badge, 2);
        } else {
          final now = tester
              .widgetList<NavRow>(find.byType(NavRow))
              .firstWhere((row) => row.label == 'Now');
          expect(now.count, 2);
        }
        expect(
          [for (final ask in wired.inbox.asks) ask.id],
          unorderedEquals(['wo-shim:decision', 'wo-rebase:recovery', 'req-1']),
        );
        final watch = MarshalWatchModel(
          host: 'local',
          factory: wired.factory,
          inbox: wired.inbox,
          now: () => DateTime.utc(2026, 11, 17, 12),
        );
        addTearDown(watch.dispose);
        expect(watch.othersInNow, 2);

        // What the finish row offered under Needs you is on the ready row.
        final ready = tester.widget<WorkRow>(find.byType(WorkRow).last);
        expect(
          [for (final action in ready.actions) action.label],
          ['Complete', 'Merge and complete'],
        );
        await tester.ensureVisible(find.widgetWithText(Btn, 'Complete'));
        await tester.pump();
        await tester.tap(find.widgetWithText(Btn, 'Complete'));
        await settle(tester);
        expect(
          wired.fixture
              .requests('local')
              .where(
                (r) =>
                    r.method == 'POST' &&
                    r.uri == '/api/factory/items/wo-ready/commands',
              ),
          hasLength(1),
        );
      });

      testWidgets('Work counts neither, and keeps the paused group', (
        tester,
      ) async {
        await pump(tester, width: width, place: Place.work());
        // The question and the stop: the desktop list keeps them as two
        // groups, and the phone page as one.
        if (width < Layout.narrow) {
          expect(find.textContaining('2 need you'), findsOneWidget);
          expect(find.text('Needs you'), findsOneWidget);
        } else {
          expect(find.text('Needs you'), findsWidgets);
          expect(find.text('Stopped'), findsWidgets);
        }
        expect(find.text('Ready to merge'), findsWidgets);
        expect(find.text('Paused'), findsOneWidget);
      });

      testWidgets('the paused item\'s own page still offers Resume and Close', (
        tester,
      ) async {
        await pump(
          tester,
          width: width,
          place: Place.work(host: 'local', id: 'wo-paused'),
        );
        expect(find.widgetWithText(Btn, 'Resume'), findsWidgets);
        expect(find.widgetWithText(Btn, 'Close'), findsWidgets);
      });
    });
  }

  Future<void> openPalette(WidgetTester tester) async {
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await settle(tester);
    expect(find.byType(CommandPalette), findsOneWidget);
  }

  Finder inPalette(Finder matching) =>
      find.descendant(of: find.byType(CommandPalette), matching: matching);

  /// The subtitle under each palette row titled [title].
  List<String> listed(WidgetTester tester, String title) {
    final palette = tester.widget<CommandPalette>(find.byType(CommandPalette));
    return [
      for (final entry in palette.entries)
        if (entry.group == 'Items' && entry.title == title)
          entry.subtitle ?? '',
    ];
  }

  for (final width in [1440.0, 390.0]) {
    testWidgets('at $width the palette lists a paused and a ready item once, '
        'by name', (tester) async {
      await pump(tester, width: width);
      await openPalette(tester);

      expect(listed(tester, 'Paused for the freeze'), [startsWith('Paused')]);
      expect(listed(tester, 'Worker rack handoff'), [
        startsWith('Ready to merge'),
      ]);
      expect(listed(tester, 'Restack the capture branch'), [
        startsWith('Needs you'),
      ]);
      expect(listed(tester, 'The work is paused'), isEmpty);
      expect(listed(tester, 'The work is ready to finish'), isEmpty);
    });
  }

  testWidgets('a Mac palette names the keys at wide width', (tester) async {
    debugDefaultTargetPlatformOverride = TargetPlatform.macOS;
    addTearDown(() => debugDefaultTargetPlatformOverride = null);
    await pump(tester, width: 1440);
    await openPalette(tester);

    expect(inPalette(find.text('\u23181')), findsOneWidget);
  });

  testWidgets('a Mac palette names no keys on a phone', (tester) async {
    debugDefaultTargetPlatformOverride = TargetPlatform.macOS;
    addTearDown(() => debugDefaultTargetPlatformOverride = null);
    await pump(tester, width: 390);
    await openPalette(tester);

    // A phone has no keys to name.
    expect(inPalette(find.text('\u23181')), findsNothing);
  });

  testWidgets('a non-Mac palette names no keys', (tester) async {
    debugDefaultTargetPlatformOverride = TargetPlatform.linux;
    addTearDown(() => debugDefaultTargetPlatformOverride = null);
    await pump(tester, width: 1440);
    await openPalette(tester);

    expect(inPalette(find.text('\u23181')), findsNothing);
  });

  testWidgets('a question picked away from Now opens its item on Work', (
    tester,
  ) async {
    await pump(tester, width: 1440, place: const Place.marshal());
    await openPalette(tester);
    await tester.tap(inPalette(find.text('Restack the capture branch')));
    await settle(tester);
    final place = tester.widget<Shell>(find.byType(Shell)).place;
    expect(place.floorItem, (host: 'local', id: 'wo-shim'));
  });

  testWidgets('a phone reaches conversation search through the palette', (
    tester,
  ) async {
    await pump(tester, width: 390, place: const Place(PlaceKind.more));
    await tester.tap(find.text('Search'));
    await settle(tester);
    await tester.ensureVisible(
      inPalette(find.text('Search agents for \u2026')),
    );
    await tester.pump();
    await tester.tap(inPalette(find.text('Search agents for \u2026')));
    await settle(tester);
    expect(find.byType(CommandPalette), findsNothing);
    expect(find.byType(SearchPopover), findsOneWidget);
  });

  Future<void> openPausedGroup(WidgetTester tester) async {
    await tester.tap(find.text('Paused').first);
    await settle(tester);
    await tester.ensureVisible(find.text('Paused for the freeze'));
    await tester.pump();
  }

  testWidgets('a form a phone row opens is the form on the item\'s page', (
    tester,
  ) async {
    final wired = await pump(tester, width: 390, place: Place.work());
    await openPausedGroup(tester);
    await tester.longPress(find.text('Paused for the freeze'));
    await settle(tester);
    await tester.tap(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.widgetWithText(Btn, 'Close'),
      ),
    );
    await settle(tester);
    // The card opens over the list, with the reason to give.
    await tester.enterText(find.byType(EditableText), 'Superseded');
    await tester.pump();
    await tester.tap(find.byTooltip('Close').first);
    await settle(tester);

    await tester.tap(find.text('Paused for the freeze'));
    await settle(tester);
    expect(find.byType(WorkItemScreen), findsOneWidget);
    expect(find.widgetWithText(Field, 'Superseded'), findsOneWidget);
    expect(
      wired.fixture.requests('local').where((r) => r.method == 'POST'),
      isEmpty,
    );
  });

  testWidgets('a palette action draws on the phone page\'s own card, and the '
      'row knows', (tester) async {
    await pump(
      tester,
      width: 390,
      place: Place.work(host: 'local', id: 'wo-paused'),
    );
    await openPalette(tester);
    await tester.tap(inPalette(find.text('Close')));
    await settle(tester);
    expect(find.byType(CommandPalette), findsNothing);
    // One form, on the page: no sheet over it.
    expect(find.byType(Field), findsOneWidget);
    expect(find.byType(Sheet), findsNothing);

    await tester.tap(find.byType(BackLink));
    await settle(tester);
    await openPausedGroup(tester);
    await tester.longPress(find.text('Paused for the freeze'));
    await settle(tester);
    // Close is already being filled in, so the row does not offer to start it
    // again, as the card does not.
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.widgetWithText(Btn, 'Close'),
      ),
      findsNothing,
    );
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.widgetWithText(Btn, 'Resume'),
      ),
      findsOneWidget,
    );
  });

  testWidgets('a phone\'s item page says what the row says, and leaves out a '
      'cost nobody reports', (tester) async {
    await pump(
      tester,
      width: 390,
      place: Place.work(host: 'local', id: 'wo-rebase'),
    );
    expect(find.byType(WorkItemScreen), findsOneWidget);
    final chip = tester.widget<Pill>(find.byType(Pill).first);
    expect(chip.label, startsWith('Stopped '));
    expect(chip.status, Status.failed);
    expect(find.text('Cost and time'), findsNothing);
    expect(find.textContaining('micro-USD'), findsNothing);
  });
}

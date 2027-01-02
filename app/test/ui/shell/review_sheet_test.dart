import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/route_translation.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/places/marshal_place.dart';
import 'package:marshal_app/src/ui/settings/settings_place.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';

import '../../model/support.dart';
import '../../support/studio_app.dart';

/// Reviewing a draft opens a sheet over the page a person is on: the page
/// stays as it was, closing decides nothing, and links still work.
void main() {
  Future<void> settle(WidgetTester tester, {int ticks = 8}) async {
    for (var i = 0; i < ticks; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }
    await tester.pump();
    await tester.pump();
  }

  FactoryItem draft(
    String id,
    String title, {
    String project = '/home/u/marshal',
    String? threadID,
  }) => factoryItem(
    id: id,
    title: title,
    state: 'draft',
    project: project,
    history: [
      if (threadID != null)
        FactoryEvent(
          sequence: 1,
          at: '2026-11-17T09:00:00Z',
          kind: 'created',
          message: 'Draft written',
          effectID: '',
          provenance: FactoryProvenance(
            clientID: 'studio',
            projectID: 'p',
            action: 'draft',
            requestID: 'r',
            threadID: threadID,
          ),
        ),
    ],
  );

  /// A local host with the drafts and a page of other work to scroll.
  List<FixtureHost> hosts({List<FactoryItem>? drafts}) => [
    FixtureHost(
      name: 'local',
      projects: [project('/home/u/marshal'), project('/home/u/gadgets')],
      agents: [
        agent(
          id: 'a-1',
          project: '/home/u/marshal',
          name: 'Reliable session recovery',
        ),
      ],
      factoryItems: [
        ...(drafts ??
            [draft('wo-1', 'First draft'), draft('wo-2', 'Second draft')]),
        for (var i = 0; i < 14; i++)
          factoryItem(
            id: 'item-$i',
            title: 'Work item $i',
            state: 'implementing',
            project: '/home/u/marshal',
          ),
        factoryItem(
          id: 'gadget-1',
          title: 'Gadget work',
          state: 'implementing',
          project: '/home/u/gadgets',
        ),
      ],
    ),
  ];

  Future<void> window(WidgetTester tester, {double width = 1440}) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
  }

  Future<void> openStudio(
    WidgetTester tester,
    StudioFixture studio, {
    Place place = const Place.floor(),
    StartPlace? startPage,
  }) async {
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pumpWidget(
      studioRouted(
        services: studio.services,
        initialPlace: place,
        startPage: startPage,
      ),
    );
    await settle(tester);
  }

  Future<StudioFixture> startStudio(
    WidgetTester tester, {
    List<FixtureHost>? fixtureHosts,
    List<Thread>? threads,
    ProjectModel Function(String host, String root)? projectFor,
  }) async {
    await window(tester);
    final studio = await StudioFixture.start(
      tester,
      hosts: fixtureHosts ?? hosts(),
      threads: threads,
      projectFor: projectFor,
    );
    addTearDown(() async {
      await tester.pumpWidget(const SizedBox.shrink());
      studio.dispose();
    });
    return studio;
  }

  /// Taps the review action Work offers for [drafts] waiting drafts.
  Future<void> tapReview(WidgetTester tester, {int drafts = 2}) async {
    final label = drafts == 1 ? 'Review the draft' : 'Review the drafts';
    await tester.ensureVisible(find.text(label));
    await tester.pump();
    await tester.tap(find.text(label));
    await settle(tester);
  }

  Finder inSheet(Finder finder) =>
      find.descendant(of: find.byType(Sheet), matching: finder);

  Finder sheetClose() => inSheet(find.byTooltip('Close'));

  testWidgets('Review on Work opens over Work', (tester) async {
    final studio = await startStudio(tester);
    await openStudio(tester, studio);

    // Narrow Work to one project and scroll it down.
    await tester.tap(find.byTooltip('Filter'));
    await tester.pump();
    await tester.tap(find.text('marshal'));
    await settle(tester);
    expect(find.text('Project: marshal'), findsOneWidget);
    await tester.ensureVisible(find.text('Review the drafts'));
    await tester.pump();
    final scrollable = tester
        .stateList<ScrollableState>(
          find.descendant(
            of: find.byType(FloorScreen),
            matching: find.byType(Scrollable),
          ),
        )
        .firstWhere((s) => s.position.axis == Axis.vertical);
    final offset = scrollable.position.pixels;
    expect(offset, greaterThan(0));

    await tester.tap(find.text('Review the drafts'));
    await settle(tester);
    expect(find.byType(Sheet), findsOneWidget);
    expect(inSheet(find.text('First draft')), findsOneWidget);
    expect(find.byType(FloorScreen), findsOneWidget);
    expect(find.text('Project: marshal'), findsOneWidget);
    expect(
      tester
          .stateList<ScrollableState>(
            find.descendant(
              of: find.byType(FloorScreen),
              matching: find.byType(Scrollable),
            ),
          )
          .firstWhere((s) => s.position.axis == Axis.vertical)
          .position
          .pixels,
      offset,
    );

    await tester.tap(sheetClose());
    await settle(tester);
    expect(find.byType(Sheet), findsNothing);
    expect(find.byType(FloorScreen), findsOneWidget);
    expect(find.text('Project: marshal'), findsOneWidget);
    expect(
      tester
          .stateList<ScrollableState>(
            find.descendant(
              of: find.byType(FloorScreen),
              matching: find.byType(Scrollable),
            ),
          )
          .firstWhere((s) => s.position.axis == Axis.vertical)
          .position
          .pixels,
      offset,
    );
  });

  testWidgets(
    'Close, Escape and a click outside each leave the draft waiting',
    (tester) async {
      final studio = await startStudio(
        tester,
        fixtureHosts: hosts(drafts: [draft('wo-1', 'Only draft')]),
      );
      await openStudio(tester, studio);
      expect(find.text('1 draft to approve'), findsOneWidget);

      Future<void> checkStillWaiting() async {
        await settle(tester);
        expect(find.byType(Sheet), findsNothing);
        expect(find.text('1 draft to approve'), findsOneWidget);
      }

      await tapReview(tester, drafts: 1);
      expect(inSheet(find.text('Only draft')), findsOneWidget);
      await tester.tap(sheetClose());
      await checkStillWaiting();

      await tapReview(tester, drafts: 1);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pump();
      await checkStillWaiting();

      await tapReview(tester, drafts: 1);
      await tester.tapAt(const Offset(10, 10));
      await tester.pump();
      await checkStillWaiting();
    },
  );

  testWidgets('a step keeps one sheet open and replaces the address', (
    tester,
  ) async {
    final studio = await startStudio(tester);
    await openStudio(tester, studio);
    await tapReview(tester);
    expect(find.byType(Sheet), findsOneWidget);
    expect(inSheet(find.text('1 of 2')), findsOneWidget);
    expect(inSheet(find.text('First draft')), findsOneWidget);
    expect(studio.address, '/review/local/wo-1');

    await tester.tap(
      inSheet(
        find.byWidgetPredicate((w) => w is Tip && w.message == 'Next draft'),
      ).first,
    );
    await settle(tester);
    expect(find.byType(Sheet), findsOneWidget);
    expect(inSheet(find.text('2 of 2')), findsOneWidget);
    expect(inSheet(find.text('Second draft')), findsOneWidget);
    expect(inSheet(find.text('First draft')), findsNothing);
    expect(studio.address, '/review/local/wo-2');
  });

  testWidgets(
    'an address that names a draft opens Work with the review over it',
    (tester) async {
      final studio = await startStudio(tester);
      await openStudio(
        tester,
        studio,
        startPage: const StartPlace(Place.review(host: 'local', id: 'wo-1')),
      );
      expect(find.byType(FloorScreen), findsOneWidget);
      expect(find.byType(Sheet), findsOneWidget);
      expect(inSheet(find.text('First draft')), findsOneWidget);
      expect(inSheet(find.text('1 of 2')), findsOneWidget);
    },
  );

  testWidgets(
    'a review address delivered after start opens Work behind the review',
    (tester) async {
      final studio = await startStudio(tester);
      await openStudio(tester, studio, place: const Place(PlaceKind.settings));
      expect(find.byType(SettingsPlace), findsOneWidget);

      await tester.binding.handlePushRoute('/review/local/wo-1');
      await settle(tester);
      expect(find.byType(FloorScreen), findsOneWidget);
      expect(find.byType(SettingsPlace), findsNothing);
      expect(find.byType(Sheet), findsOneWidget);
      expect(inSheet(find.text('First draft')), findsOneWidget);

      await tester.tap(sheetClose());
      await settle(tester);
      expect(find.byType(Sheet), findsNothing);
      expect(find.byType(FloorScreen), findsOneWidget);
      expect(studio.address, '/work');
    },
  );

  testWidgets(
    'a review address delivered after start asks before losing an unsaved edit',
    (tester) async {
      late ProjectModel edited;
      final studio = await startStudio(
        tester,
        projectFor: (host, root) => edited = ProjectModel(
          root: root,
          name: 'marshal',
          read: () async => ProjectSettingsVersion(
            settings: ProjectSettings.fromJson({
              'routing': {'profile': 'balanced'},
              'mode': 'act',
              'intake': {'repoId': 'repo-1'},
              'factoryDefaults': {'targetBranch': 'main', 'maxRounds': 3},
            }),
            etag: 'v1',
          ),
          write: (next, etag) async =>
              ProjectSettingsVersion(settings: next, etag: 'v2'),
        ),
      );
      const projectPlace = Place(
        PlaceKind.project,
        host: 'local',
        id: '/home/u/marshal',
      );
      await openStudio(tester, studio, place: projectPlace);
      expect(find.text('Defaults'), findsOneWidget);
      await tester.runAsync(() => edited.load());
      await tester.pump();
      expect(edited.loaded, isTrue);
      expect(edited.error, isNull);
      edited.setRounds('7');
      await tester.pump();
      expect(edited.hasUnsavedEdits, isTrue);

      await tester.binding.handlePushRoute('/review/local/wo-1');
      await settle(tester);
      expect(find.text('Leave without saving?'), findsOneWidget);
      expect(inSheet(find.text('First draft')), findsNothing);

      await tester.tap(find.text('Keep editing'));
      await settle(tester);
      expect(find.byType(Sheet), findsNothing);
      expect(find.text('Defaults'), findsOneWidget);
      expect(find.byType(FloorScreen), findsNothing);
      expect(studio.address, formatPlace(projectPlace));
      expect(edited.hasUnsavedEdits, isTrue);

      await tester.binding.handlePushRoute('/review/local/wo-1');
      await settle(tester);
      expect(find.text('Leave without saving?'), findsOneWidget);
      await tester.tap(find.text('Discard the edit'));
      await settle(tester);
      expect(find.byType(FloorScreen), findsOneWidget);
      expect(inSheet(find.text('First draft')), findsOneWidget);
      expect(studio.address, '/review/local/wo-1');
    },
  );

  testWidgets(
    'a review address left waiting at the guard does not win over a newer one',
    (tester) async {
      late ProjectModel edited;
      final studio = await startStudio(
        tester,
        projectFor: (host, root) => edited = ProjectModel(
          root: root,
          name: 'marshal',
          read: () async => ProjectSettingsVersion(
            settings: ProjectSettings.fromJson({
              'routing': {'profile': 'balanced'},
              'mode': 'act',
              'intake': {'repoId': 'repo-1'},
              'factoryDefaults': {'targetBranch': 'main', 'maxRounds': 3},
            }),
            etag: 'v1',
          ),
          write: (next, etag) async =>
              ProjectSettingsVersion(settings: next, etag: 'v2'),
        ),
      );
      const projectPlace = Place(
        PlaceKind.project,
        host: 'local',
        id: '/home/u/marshal',
      );
      await openStudio(tester, studio, place: projectPlace);
      await tester.runAsync(() => edited.load());
      await tester.pump();
      edited.setRounds('7');
      await tester.pump();
      expect(edited.hasUnsavedEdits, isTrue);

      // The review address asks the guard, and waits for the answer.
      await tester.binding.handlePushRoute('/review/local/wo-1');
      await settle(tester);
      expect(find.text('Leave without saving?'), findsOneWidget);

      // A newer review address arrives while the question is still open, and
      // asks its own question above it.
      await tester.binding.handlePushRoute('/review/local/wo-2');
      await settle(tester);
      expect(find.text('Leave without saving?'), findsNWidgets(2));

      // The newer address keeps the person editing: it puts the page's own
      // address back on the router. The question the first address asked is
      // still open, and answering it now adopts nothing: the first address is
      // no longer the one the router names, and its answer throws nothing away.
      await tester.tap(find.text('Keep editing').last);
      await settle(tester);
      expect(edited.hasUnsavedEdits, isTrue);
      await tester.tap(find.text('Discard the edit').last);
      await settle(tester);

      expect(find.byType(Sheet), findsNothing);
      expect(find.byType(FloorScreen), findsNothing);
      expect(find.text('Defaults'), findsOneWidget);
      expect(studio.address, formatPlace(projectPlace));
      expect(edited.hasUnsavedEdits, isTrue);
    },
  );

  testWidgets('going back to the page\'s address closes the review', (
    tester,
  ) async {
    final studio = await startStudio(tester);
    await openStudio(tester, studio);
    await tapReview(tester);
    expect(find.byType(Sheet), findsOneWidget);

    await tester.binding.handlePushRoute('/work');
    await settle(tester);
    expect(find.byType(Sheet), findsNothing);
    expect(find.byType(FloorScreen), findsOneWidget);
    expect(find.text('2 drafts to approve'), findsOneWidget);
  });

  testWidgets('Ask for a change closes the review and opens Marshal', (
    tester,
  ) async {
    final studio = await startStudio(
      tester,
      fixtureHosts: hosts(drafts: [draft('wo-1', 'Only draft')]),
    );
    await openStudio(tester, studio);
    await tapReview(tester, drafts: 1);
    expect(inSheet(find.text('Only draft')), findsOneWidget);

    await tester.tap(inSheet(find.text('Ask for a change')));
    await settle(tester);
    expect(find.byType(Sheet), findsNothing);
    expect(find.byType(MarshalPlaceHost), findsOneWidget);
    expect(studio.address, '/marshal/local/home');
  });

  testWidgets(
    'a link in the Thread tab closes the review and opens its place',
    (tester) async {
      const thread = Thread(
        id: 'a-1',
        title: 'Review me',
        projectIDs: [],
        sessionID: 's-1',
        state: ThreadState.threadIdle,
        line: 'Waiting for you',
        revision: 1,
        createdAt: '2026-11-17T11:00:00Z',
        activeAt: '2026-11-17T11:00:00Z',
      );
      final studio = await startStudio(
        tester,
        fixtureHosts: hosts(
          drafts: [draft('wo-1', 'Only draft', threadID: 'a-1')],
        ),
        threads: const [thread],
      );
      studio.model.servePost('local', '/api/threads/a-1/open', thread.toJson());
      studio.model.serve(
        'local',
        '/api/sessions/s-1/stack',
        const StackSnapshot(
          sessionID: 's-1',
          rev: 1,
          roots: ['turn:1'],
          nodes: [
            WireNode(
              id: 'turn:1',
              kind: 'turn',
              children: ['msg:1', 'final:1'],
            ),
            WireNode(
              id: 'msg:1',
              kind: 'message',
              parent: 'turn:1',
              message: WireMessage(role: 'user', content: 'Where do I go?'),
            ),
            WireNode(
              id: 'final:1',
              kind: 'final',
              parent: 'turn:1',
              message: WireMessage(
                role: 'assistant',
                content: 'Open [settings](/settings) from here.',
              ),
            ),
          ],
        ).toJson(),
      );
      await openStudio(tester, studio);
      await tapReview(tester, drafts: 1);
      await tester.tap(inSheet(find.text('Thread')));
      await settle(tester);
      expect(find.textContaining('Open'), findsWidgets);

      await tester.tapOnText(find.textRange.ofSubstring('settings'));
      await settle(tester);
      expect(find.byType(Sheet), findsNothing);
      expect(find.byType(SettingsPlace), findsOneWidget);
    },
  );

  testWidgets(
    'words typed in the Thread tab are there when the review opens again',
    (tester) async {
      const thread = Thread(
        id: 'a-1',
        title: 'Review me',
        projectIDs: [],
        sessionID: 's-1',
        state: ThreadState.threadIdle,
        line: 'Waiting for you',
        revision: 1,
        createdAt: '2026-11-17T11:00:00Z',
        activeAt: '2026-11-17T11:00:00Z',
      );
      final studio = await startStudio(
        tester,
        fixtureHosts: hosts(
          drafts: [draft('wo-1', 'Only draft', threadID: 'a-1')],
        ),
        threads: const [thread],
      );
      await openStudio(tester, studio);
      await tapReview(tester, drafts: 1);
      await tester.tap(inSheet(find.text('Thread')));
      await settle(tester);
      await tester.enterText(
        find.byType(EditableText).last,
        'half typed words',
      );
      await tester.pump();

      await tester.tap(sheetClose());
      await settle(tester);
      expect(find.byType(Sheet), findsNothing);

      await tapReview(tester, drafts: 1);
      await tester.tap(inSheet(find.text('Thread')));
      await settle(tester);
      expect(find.text('half typed words'), findsOneWidget);
    },
  );

  testWidgets('Discard asks over the review, and Cancel returns to it', (
    tester,
  ) async {
    final studio = await startStudio(
      tester,
      fixtureHosts: hosts(drafts: [draft('wo-1', 'Only draft')]),
    );
    await openStudio(tester, studio);
    await tapReview(tester, drafts: 1);
    expect(inSheet(find.text('Only draft')), findsOneWidget);

    await tester.tap(inSheet(find.text('Discard')));
    await settle(tester);
    expect(find.text('Discard this draft?'), findsOneWidget);

    await tester.tap(find.text('Cancel'));
    await settle(tester);
    expect(find.text('Discard this draft?'), findsNothing);
    expect(find.byType(Sheet), findsOneWidget);
    expect(inSheet(find.text('Only draft')), findsOneWidget);
  });

  testWidgets('a draft approved elsewhere says so in the open review', (
    tester,
  ) async {
    final studio = await startStudio(
      tester,
      fixtureHosts: hosts(drafts: [draft('wo-1', 'Only draft')]),
    );
    await openStudio(tester, studio);
    await tapReview(tester, drafts: 1);
    expect(inSheet(find.text('Only draft')), findsOneWidget);

    final approved = factoryItem(
      id: 'wo-1',
      title: 'Only draft',
      state: 'implementing',
      project: '/home/u/marshal',
      version: 2,
    );
    await tester.runAsync(() async {
      studio.model.serve('local', '/api/factory/items', {
        'items': [factorySummaryJson(approved)],
        'closedWorkerIds': <String>[],
      });
      studio.model.serve('local', '/api/factory/items/wo-1', {
        'item': approved.toJson(),
      });
      await studio.services.factory.factory!.refresh('local');
    });
    await settle(tester);
    expect(inSheet(find.text('This is no longer a draft')), findsOneWidget);
  });
}

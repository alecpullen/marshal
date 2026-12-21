import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/drafts_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/new_work/project_composer.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart'
    show FixtureHost, ModelFixture, agent, project;
import '../../support/fake_services.dart';

/// A composer whose routes only answer what the Drafts menu needs: it starts
/// nothing and reads no session.
NewWorkModel _newWork() => NewWorkModel(
  defaults: NewWorkDefaults.fromProject(
    const ProjectStatus(
      root: '/home/u/alpha',
      available: true,
      trust: TrustState.trustTrusted,
      isolation: 'available',
    ),
  ),
  recentPrompts: () async => const RecentPrompts(prompts: []),
  issues: (project) async => const [],
  recipes: () async => const [],
  spawn: (request) async => const SpawnResult(agentID: 'a-9'),
  options: const {},
  notes: const {},
);

/// A draft the bridge holds, as a list route answers it.
final _held = WorkingDraft(
  id: 'draft-1',
  projectRoot: '/home/u/alpha',
  version: 4,
  state: 'editing',
  content: const WorkingDraftContent(
    title: 'Tidy the docs',
    plan: 'The readme first.',
    spec: '',
    repoID: 'repo-1',
    targetBranchOverride: '',
    workspaceOverride: '',
    implementerOverride: '',
    reviewerOverride: '',
    reviewerInstructions: '',
    maxRoundsOverride: '',
    ciPollOverride: '',
    ciWaitOverride: '',
    checksMode: 'inherit',
    expectedChecksText: '',
    native: true,
    nativeChosen: true,
    implementerAuto: true,
    noRequiredCIAcknowledged: false,
  ),
  updatedAt: '2026-12-04T10:00:00Z',
);

void main() {
  testWidgets('a draft the bridge returns appears in the composer’s menu', (
    tester,
  ) async {
    // The composer reads its drafts once and draws what the bridge answers. A
    // place that captures the empty list its first build saw and never listens
    // for the read would keep saying "No unfinished drafts" — leaving a draft
    // kept by a review invisible until some unrelated rebuild re-read it.
    //
    // The list is delivered by hand so the menu is asserted with no other
    // reason to rebuild the place: only the subscription can put the draft
    // there.
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          // One agent keeps the shell from reading the host as unreachable.
          agents: [agent(id: 'a-1', project: '/home/u/alpha')],
        ),
      ]),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);

    final listed = Completer<List<WorkingDraft>>();
    DraftsModel drafts() => DraftsModel(
      projectRoot: '/home/u/alpha',
      create: (request) async => throw StateError('nothing is created here'),
      save: (id, request) async => throw StateError('nothing is saved here'),
      read: (id) async => throw StateError('nothing is read here'),
      list: (root) => listed.future,
      remove: (id, request) async {},
      convert: (id, request) async =>
          throw StateError('nothing is converted here'),
    );

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inbox,
            newWorkFor: (host, root) => _newWork(),
            draftsFor: (host, root) => drafts(),
          ),
          initialPlace: Place.conversation(host: 'local', id: '/home/u/alpha'),
        ),
      ),
    );
    await tester.pump();

    // The bridge answers after the place has been built.
    listed.complete([_held]);
    await tester.pump();
    await tester.pump();

    await tester.tap(find.text(ProjectComposer.optionsLabel).last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Drafts').last);
    await tester.pumpAndSettle();

    expect(find.text('Tidy the docs'), findsOneWidget);
    expect(find.text('No unfinished drafts'), findsNothing);
  });
}

import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show ProjectSettingsVersion;
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/model/expected_checks.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/plan_handoff_model.dart';
import 'package:marshal_app/src/model/plan_snapshot.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/run_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide ThreadKind;
import 'package:marshal_app/src/ui/shell/shell.dart' show reviewForPlan;
import 'package:marshal_app/src/ui/thread/plan_handoff_sheet.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';

/// F6 plan 2's end-to-end flows: a plan becomes a work item through one sheet,
/// and a plan run is followed to its first commit.
///
/// It is a model-level end-to-end rather than `integration_test`: this machine
/// has no Linux toolchain for a device app (recorded in
/// `docs/studio-flutter/f6-2-planning-runs.md`). A widget test does host the
/// loop a tap starts — `tester.runAsync` lets the fixture bridge's real socket
/// answer, which `planning_test.dart`'s snapshot and `project_page_test.dart`'s
/// discovery tap both use — so what this file adds is the flows that cross
/// models and places: one plan through the planner, the sheet and the store,
/// and one run through its first commit and its gate. The screens' drawing and
/// their actions are covered by `planning_test.dart`, `handoff_sheet_test.dart`,
/// `project_page_test.dart` and `f6_1_e2e_test.dart`'s neighbours; this file
/// covers the flows themselves.
void main() {
  // The end-to-end flow, from where a person starts it: a planning thread's
  // header, the sheet it opens, the capture that freeze takes, the review of
  // that capture, and the work item the handoff makes. Every step here is a
  // press and none calls the model, because the fault this test exists for was
  // a handoff path that never froze anything at all (external agents plan 5,
  // task 7).
  testWidgets('a plan becomes a work item, from the header', (tester) async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    // The planning thread: what the agent last said is the plan.
    final thread = ThreadRef(
      host: 'local',
      id: 'a-1',
      project: '/home/u/alpha',
      title: 'Project page',
      kind: ThreadKind.agent,
      status: ThreadStatus.idle,
      headline: '',
      planning: true,
      lastActive: DateTime.utc(2026, 11, 17, 4),
    );
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          WireNode(id: 'turn:1', kind: 'turn', children: const ['final:1']),
          const WireNode(
            id: 'final:1',
            kind: 'final',
            parent: 'turn:1',
            message: WireMessage(
              role: 'assistant',
              content: '## Task 1\nRead the intake.\n',
            ),
          ),
        ],
      ),
    );
    addTearDown(store.dispose);

    // What the capture freezes: exactly the text the sheet held.
    final captures = <PlannerSnapshotRequest>[];
    final plan = PlanHandoffModel(
      agentID: thread.id,
      lastAnswer: () => finalAnswerOf(store),
      capture: (request) async {
        captures.add(request);
        return PlannerSnapshotReply(
          id: 'snap-1',
          sha256: '9f2c1a55',
          baseCommit: 'base-1',
          artifacts: [
            PlannerSnapshotArtifact(
              kind: 'plan',
              content: request.plan,
              sha256: 'a1',
            ),
            PlannerSnapshotArtifact(
              kind: 'spec',
              content: request.spec,
              sha256: 'a2',
            ),
          ],
          files: const [],
          createdAt: '2026-11-17T04:00:00Z',
          rejected: const [],
        );
      },
    );
    addTearDown(plan.dispose);

    // The item the handoff route answers: the plan the capture froze.
    final draftItem = factoryItem(
      id: 'item-1',
      title: 'Project page',
      state: 'draft',
      plan: '## Task 1\nRead the intake.\n',
      project: '/home/u/alpha',
    );
    fixture.bridges['local']!.reply(
      'POST',
      '/api/agents/a-1/plan/snapshots/snap-1/handoff',
      FakeReply(
        201,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({'item': draftItem.toJson()}),
      ),
    );

    // The review the shell builds from the capture, on the host's own choices.
    HandoffModel? lastReview;
    Future<HandoffModel> build(
      String host,
      String project,
      String title,
      String plan,
      String spec, {
      String? agentID,
      PlanSnapshot? snapshot,
      WorkingDraft? draft,
    }) async {
      final review = HandoffModel(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          maxRounds: 3,
          expectedChecks: [
            ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
          ],
        ),
        projectRoot: project,
        title: title,
        plan: plan,
        spec: spec,
        choices: const HandoffChoices(
          repositories: [
            HandoffRepository(
              id: 'repo-1',
              url: 'https://github.com/acme/alpha',
              branch: 'main',
              forge: 'github',
              credential: RepositoryCredential.ready,
            ),
          ],
          models: [
            ModelChoice(
              ref: 'local/single',
              provider: 'local',
              model: 'single',
            ),
          ],
          defaultModel: 'local/single',
          reviewerModel: 'local/single',
          configuredProviders: {'local'},
        ),
        reviewedSnapshot: snapshot,
        agentID: agentID,
        create: (draft) => factory.create(host, draft),
        handoffSnapshot: (agent, snapshotID, request) =>
            factory.handoff(host, agent, snapshotID, request),
      );
      // The sheet that shows it disposes it; this only reads what it said.
      lastReview = review;
      return review;
    }

    String? opened;
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Builder(
          builder: (context) => ThreadScreen(
            thread: thread,
            store: store,
            view: ThreadViewState(),
            onHandToFactory: () => unawaited(
              showPlanHandoffSheet(
                context,
                plan,
                host: thread.host,
                review: (snapshot) =>
                    reviewForPlan(build, thread, plan, snapshot),
              ).then((item) => opened = item),
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    // The header's control opens the sheet, and nothing is frozen until the
    // press.
    await tester.tap(find.widgetWithText(Btn, 'Hand to the factory'));
    await tester.pumpAndSettle();
    expect(captures, isEmpty);
    expect(find.textContaining('Read the intake'), findsWidgets);

    await tester.tap(find.widgetWithText(Btn, 'Freeze and review'));
    await tester.pumpAndSettle();
    expect(captures.single.plan, '## Task 1\nRead the intake.\n');
    expect(captures.single.paths, isEmpty);

    // The review the sheet opens is the one the capture was frozen for, and
    // approving posts through the capture's own route.
    expect(find.text('Create the factory draft'), findsOneWidget);
    for (var attempt = 0; attempt < 5 && opened == null; attempt++) {
      await tester.runAsync(() async {
        if (attempt == 0) {
          await tester.tap(
            find.widgetWithText(Btn, 'Create the factory draft'),
          );
        }
        await Future<void>.delayed(const Duration(milliseconds: 100));
      });
      await tester.pumpAndSettle();
    }

    expect(opened, 'item-1', reason: 'the review said ${lastReview?.failure}');
    final posted = jsonDecode(
      fixture
          .requests('local')
          .lastWhere(
            (request) =>
                request.method == 'POST' && request.uri.contains('/handoff'),
          )
          .body,
    ) as Map<String, dynamic>;
    expect(posted['plan'], '## Task 1\nRead the intake.\n');
    final config = posted['config'] as Map<String, dynamic>;
    expect(config['repoId'], 'repo-1');
    expect(config['hostId'], 'local');
    expect(config['targetBranch'], 'main');
    expect(config['implementerRouting'], {'model': 'local/single'});

    // The item is the factory store's, and it opens as a work item's thread.
    final item = factory.byId('local', 'item-1');
    expect(item, isNotNull);
    expect(WorkItemView.of('local', item!).stage, Stage.plan);
    expect(threadOfItem('local', item).kind, ThreadKind.workItem);
  });

  test('a plan run is followed to its first commit', () async {
    SDDRun digest({
      required int done,
      required int current,
      required String phase,
      required List<Map<String, Object?>> tasks,
      Map<String, Object?>? gate,
    }) => SDDRun.fromJson({
      'active': true,
      'planName': 'F6 plan 2',
      'branch': 'sdd/run-1',
      'totalTasks': 2,
      'doneTasks': done,
      'currentTask': current,
      'phase': phase,
      'fixRound': 0,
      'maxFixRounds': 3,
      'tokensUsed': 0,
      'tokensMax': 200000,
      'finished': false,
      'succeeded': false,
      'startedAt': 1763351900000,
      'tasks': tasks,
      'gate': gate,
    });

    Map<String, Object?> task(
      int n,
      String title,
      String status, {
      List<int> dependsOn = const [],
      int? endedAt,
      Map<String, Object?>? commit,
      List<Map<String, Object?>> stages = const [],
    }) => {
      'n': n,
      'title': title,
      'dependsOn': dependsOn,
      'status': status,
      'startedAt': 1763351900000,
      'endedAt': ?endedAt,
      'commit': commit,
      'fixRounds': 0,
      'stages': stages,
    };

    final started = digest(
      done: 0,
      current: 1,
      phase: 'implement',
      tasks: [
        task(
          1,
          'Read the item',
          'active',
          stages: [
            {'name': 'implement', 'state': 'active'},
          ],
        ),
        task(2, 'Approve it', 'pending', dependsOn: [1]),
      ],
    );

    final answered = <String>[];
    final run = RunModel(
      agentID: 'a-run',
      run: started,
      answer: (words) async => answered.add(words),
    );
    addTearDown(run.dispose);

    expect(run.running, isTrue);
    expect(run.progress, 'implement · 0 of 2');
    expect(run.tasks.first.commitSHA, isEmpty);
    expect(run.tasks.first.cell(RunLane.implement).state, CellState.running);

    // The first task reaches its commit, and the run stops on a question.
    final committed = digest(
      done: 1,
      current: 2,
      phase: 'verify',
      gate: {'taskN': 2, 'question': 'Regenerate the fixtures in this commit?'},
      tasks: [
        task(
          1,
          'Read the item',
          'done',
          endedAt: 1763351990000,
          commit: {'base': 'base-1', 'head': 'abcdef1234567'},
          stages: [
            {'name': 'implement', 'state': 'done'},
            {
              'name': 'verify',
              'state': 'done',
              'detail': 'go test ./... passed',
            },
            {'name': 'review', 'state': 'done'},
            {'name': 'commit', 'state': 'done'},
          ],
        ),
        task(
          2,
          'Approve it',
          'active',
          dependsOn: [1],
          stages: [
            {'name': 'implement', 'state': 'active'},
          ],
        ),
      ],
    );
    run.apply(committed);

    final first = run.tasks.first;
    for (final lane in RunLane.all) {
      expect(
        first.cell(lane).state,
        CellState.passed,
        reason: 'the ${lane.toLowerCase()} lane passed for task 1',
      );
    }
    expect(first.commitSHA, 'abcdef1');
    expect(first.cells[RunLane.commit]!.commit, 'abcdef1');
    expect(run.progress, 'verify · 1 of 2');
    expect(run.hasGate, isTrue);
    expect(run.gateTask, 2);
    expect(run.gateQuestion, 'Regenerate the fixtures in this commit?');
    // The graph has a layer per dependency step, and the timeline has a bar
    // per stage the run reported.
    expect(run.graph.nodes, hasLength(2));
    expect(run.timeline, isNotEmpty);

    await run.answer('yes, in this commit');
    expect(answered, ['yes, in this commit']);

    // The project page lists the same run, with the digest it can open.
    final projects = ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      read: () async => ProjectSettingsVersion(
        settings: ProjectSettings.fromJson({
          'intake': {'repoId': 'repo-1'},
        }),
        etag: 'v1',
      ),
      write: (settings, etag) async =>
          ProjectSettingsVersion(settings: settings, etag: 'v2'),
      readRuns: () async => [
        RunListEntry.fromJson({
          'agentId': 'a-run',
          'name': 'Plan run',
          'project': '/home/u/alpha',
          'run': committed.toJson(),
          'at': 1763352000000,
        }),
      ],
    );
    addTearDown(projects.dispose);
    await projects.loadRuns();

    final listed = projects.runs.single;
    expect(listed.progress, '1 of 2');
    expect(listed.status, ThreadStatus.running);
    expect(listed.line, 'verify · sdd/run-1');
    expect(listed.digest, isNotNull);

    // A run opened from that row draws the same tasks.
    final opened = RunModel.fromDigest(listed.agentID, listed.digest!);
    addTearDown(opened.dispose);
    expect(opened.tasks.first.commitSHA, 'abcdef1');
  });
}

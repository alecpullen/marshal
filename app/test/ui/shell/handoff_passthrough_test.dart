import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/plan_handoff_model.dart';
import 'package:marshal_app/src/model/plan_snapshot.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

/// A planning thread's plan: the sheet collects it from the thread's answer,
/// and the capture it freezes is what the review is bound to.
PlanHandoffModel _plan() {
  final model = PlanHandoffModel(
    agentID: 'a-1',
    lastAnswer: () => '## Task 1\nFrozen plan.\n',
    capture: (request) async => PlannerSnapshotReply(
      id: 'snap-1',
      sha256: 'a1b2c3d4e5f6',
      baseCommit: 'c0ffee1',
      artifacts: const [
        PlannerSnapshotArtifact(
          kind: 'plan',
          content: '## Task 1\nFrozen plan.\n',
          sha256: 'p1',
        ),
        PlannerSnapshotArtifact(
          kind: 'spec',
          content: 'Frozen specification.',
          sha256: 's1',
        ),
      ],
      files: const [],
      createdAt: '2026-11-17T04:00:00Z',
      rejected: const [],
    ),
  );
  addTearDown(model.dispose);
  return model;
}

/// What a capture froze: the plan and the specification the review shows, and
/// the commit it was taken at.
const _snapshot = PlanSnapshot(
  id: 'snap-1',
  sha256: 'a1b2c3d4e5f6',
  baseCommit: 'c0ffee1',
  plan: '## Task 1\nFrozen plan.\n',
  spec: 'Frozen specification.',
);

final _thread = ThreadRef(
  host: 'local',
  id: 'a-1',
  project: '/home/u/marshal',
  title: 'Planning',
  kind: ThreadKind.agent,
  status: ThreadStatus.idle,
  headline: '',
  planning: true,
  lastActive: DateTime.utc(2026, 11, 17, 4),
);

void main() {
  // The one binding that makes a handoff review review the capture: without
  // it the sheet still opens, still creates a draft, and silently sends text
  // nobody froze. Only reading the arguments the place passes can catch that,
  // so this is the test for it (`_ThreadPlace._handToFactory`).
  test('the review is bound to the capture the person reviewed', () async {
    final plan = _plan();

    (String, String, String)? seen;
    String? seenPlan;
    String? seenSpec;
    String? seenAgent;
    PlanSnapshot? seenSnapshot;
    final built = <HandoffModel>[];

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
      seen = (host, project, title);
      seenPlan = plan;
      seenSpec = spec;
      seenAgent = agentID;
      seenSnapshot = snapshot;
      final review = HandoffModel(
        defaults: const ProjectDefaults(repoID: 'repo-1'),
        projectRoot: project,
        title: title,
        plan: plan,
        spec: spec,
        // The host's own choices: the review is built as the Studio builds
        // it, on what the bridge offers.
        choices: const HandoffChoices(
          repositories: [
            HandoffRepository(
              id: 'repo-1',
              url: 'https://github.com/acme/one',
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
        handoffSnapshot: (planner, snapshotID, request) =>
            throw UnimplementedError(),
        create: (draft) => throw UnimplementedError(),
      );
      built.add(review);
      return review;
    }

    final review = await reviewForPlan(build, _thread, plan, _snapshot);
    for (final each in built) {
      addTearDown(each.dispose);
    }

    // The project the plan belongs to travels, and the capture is the one the
    // freeze answered, not a copy or a null.
    expect(seen, (_thread.host, _thread.project, _thread.title));
    expect(seenPlan, _snapshot.plan);
    expect(seenSpec, _snapshot.spec);
    // The route a capture-bound handoff posts to is the planning thread's own,
    // which is the agent the capture belongs to.
    expect(seenAgent, plan.agentID);
    expect(seenSnapshot, same(_snapshot));
    // And the review the person sees is the bound one: it sends the capture's
    // bytes and names the planner the route needs.
    expect(review.boundToSnapshot, isTrue);
    expect(review.agentID, plan.agentID);
    expect(review.editSnapshot?.sha256, 'a1b2c3d4e5f6');
    expect(review.editSnapshot?.baseCommit, 'c0ffee1');
    // The review shows the frozen text, never a field's later one.
    expect(review.planToSend, _snapshot.plan);
    expect(review.specToSend, _snapshot.spec);
  });
}

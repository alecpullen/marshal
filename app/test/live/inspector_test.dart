import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';

import 'live_bridge.dart';

/// The inspector, the review threads and the pulls list, against the bridge
/// `TestStudioAgainstTheBridge` serves.
///
/// The diff, the file tree and one file's content are the scripted agent's
/// answers, because that is where a session's work lives: the bridge proxies
/// them, and a wrong route or query key fails here before a person opens a
/// change.
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  group('inspector', () {
    test('diff answers the change the session reports', () async {
      final diff = await live!.client.diff(live.agent);
      // The fixture committed README.md with `one` and left `two` uncommitted,
      // so the diff is git's own: the added line, and the file it is in.
      expect(diff.diff, contains('README.md'));
      expect(diff.diff, contains('+two'));
      expect(
        diff.files.map((f) => f.path),
        contains('README.md'),
        reason: 'the diff answered no file list',
      );
      expect(diff.files.single.added, 1);
      expect(diff.files.single.removed, 0);
    }, skip: skip);

    test('files answers the tree it is asked for', () async {
      final files = await live!.client.files(live.agent, '');
      // The PR 216 fault class: a tree that answers a different root than the
      // one seeded is exactly what a fake cannot catch.
      expect(
        files.root,
        live.project,
        reason: 'the file tree answered a root that is not the seeded project',
      );
      expect(files.path, isEmpty);
      expect(
        files.entries.map((e) => e.name),
        contains('README.md'),
        reason: 'the seeded checkout\'s file is not in the tree: $files',
      );
      final readme = files.entries.firstWhere((e) => e.name == 'README.md');
      expect(readme.dir, isFalse);
      expect(readme.size, greaterThan(0));
    }, skip: skip);

    test('file answers one file\'s content', () async {
      final file = await live!.client.file(live.agent, 'README.md');
      expect(file.path, 'README.md');
      // The working-tree bytes, which is the uncommitted half of the change.
      expect(file.content, 'one\ntwo\n');
      expect(file.binary, isFalse);
      expect(file.truncated, isFalse);
    }, skip: skip);

    test('commitDraft answers the message the session proposes', () async {
      final draft = await live!.client.commitDraft(live.agent);
      expect(draft.message, 'Update README.md');
    }, skip: skip);

    test('stepDiffs answers the steps envelope', () async {
      final steps = await live!.client.stepDiffs(live.agent);
      // The scripted agent records no per-step diff, so an empty list is the
      // answer a correct query gives; a wrong route answers nothing at all and
      // throws before this.
      expect(steps.steps, isEmpty);
    }, skip: skip);

    test('node answers one node\'s detail', () async {
      final detail = await live!.client.node(live.agent, 's1');
      expect(detail.node.id, 's1');
    }, skip: skip);

    test('lastRequest answers the newest request', () async {
      // The scripted agent has made none: what this pins is that the route
      // answers the shape the client decodes.
      final last = await live!.client.lastRequest(live.agent);
      expect(last?.request, isNull);
    }, skip: skip);

    test('gate answers nothing before the gate has run', () async {
      expect(await live!.client.gate(live.agent), isNull);
    }, skip: skip);

    test('review comments are added, listed and resolved', () async {
      final comment = await live!.client.addReviewComment(
        live.agent,
        const ReviewCommentRequest(
          path: 'README.md',
          line: 2,
          side: 'new',
          quote: 'two',
          body: 'the live suite left this',
        ),
      );
      expect(comment.id, isNotEmpty);
      expect(comment.body, 'the live suite left this');

      expect(
        (await live.client.reviewComments(live.agent)).map((c) => c.id),
        contains(comment.id),
        reason: 'a comment the bridge stored is not in the list',
      );

      await live.client.resolveReviewComment(live.agent, comment.id);
      final resolved = (await live.client.reviewComments(live.agent))
          .firstWhere((c) => c.id == comment.id);
      expect(
        resolved.resolvedAt,
        isNotNull,
        reason: 'a resolved comment has to record when it was closed',
      );
    }, skip: skip);

    test(
      'verify runs the gate the agent answers, and gate reads it back',
      () async {
        final result = await live!.client.verify(live.agent);
        expect(
          result.result?.ok,
          isTrue,
          reason: 'the gate the agent answered did not come back as passed',
        );
        // The bridge proxies the gate to the agent (exit.go verifySession), so
        // the call is asserted there as well.
        await live.waitForCall('session/verify');

        final gate = await live.client.gate(live.agent);
        expect(
          gate?.result?.ok,
          isTrue,
          reason: 'a gate that ran is not stored',
        );
      },
      skip: skip,
    );

    test('issues lists the open issue the forge reports', () async {
      final repoID = live!.extra('issuesRepo');
      expect(
        repoID,
        isNotEmpty,
        reason: 'the fixture registered no issues repo',
      );
      final issues = await live.client.issues(repoID);
      expect(
        issues.map((i) => i.number),
        contains(3),
        reason: 'the issue the stub reports is not in the list: $issues',
      );
      final one = issues.firstWhere((i) => i.number == 3);
      expect(one.title, 'The live issue');
      expect(one.body, contains('cold start'));
      // The labels are the field a repo's issue query filters on, so an answer
      // that lost them would pass a narrower read.
      expect(one.labels, contains('bug'));
    }, skip: skip);

    test('pulls lists the pull request the fixture recorded', () async {
      final pulls = await live!.client.pulls();
      final seeded = pulls.where((p) => p.repoID == 'alpha').toList();
      expect(
        seeded,
        hasLength(1),
        reason: 'the seeded pull request is not in the list: $pulls',
      );
      final one = await live.client.pull(seeded.single.id);
      expect(one.number, 7);
      expect(one.title, 'Tidy the alpha handler');
      expect(one.headRef, 'feature/alpha');
    }, skip: skip);
  });
}

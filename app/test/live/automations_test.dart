import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';

import 'live_bridge.dart';

/// Schedules, recipes, watches, review drafts and the CI fixer's history,
/// against the bridge `TestStudioAgainstTheBridge` serves.
///
/// Each write reads back through the list it belongs to: a route that accepted
/// a schedule proves nothing about whether the scheduler holds it.
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  group('automations', () {
    test(
      'schedules list the seeded one, and create and delete round trip',
      () async {
        final seeded = live!.extra('schedule');
        expect(seeded, isNotEmpty, reason: 'the fixture seeded no schedule');
        expect(
          (await live.client.schedules()).map((s) => s.id),
          contains(seeded),
          reason: 'the seeded schedule is not in the list',
        );

        final created = await live.client.saveSchedule(
          Schedule(
            id: '',
            name: 'live schedule',
            recipe: 'fix-ci',
            cron: '0 3 * * *',
            enabled: true,
            ownerID: 'local',
            project: live.project,
            inputs: const {'check': 'build'},
          ),
        );
        expect(
          created.id,
          isNotEmpty,
          reason: 'a created schedule answered no id',
        );

        expect(
          (await live.client.schedules()).map((s) => s.id),
          contains(created.id),
          reason: 'a created schedule is not in the list',
        );

        await live.client.deleteSchedule(created.id);
        final after = (await live.client.schedules()).map((s) => s.id).toList();
        expect(
          after,
          isNot(contains(created.id)),
          reason: 'a deleted schedule is still listed',
        );
        expect(
          after,
          contains(seeded),
          reason: 'deleting one schedule removed the seeded one beside it',
        );
      },
      skip: skip,
    );

    test('recipes list the built-in and the seeded one, and save, copy and '
        'delete round trip', () async {
      final seeded = live!.extra('recipe');
      expect(seeded, isNotEmpty, reason: 'the fixture seeded no recipe');
      final listed = await live.client.recipes();
      expect(
        listed.map((r) => r.name),
        containsAll(<String>['fix-ci', seeded]),
        reason: 'the built-in or the seeded recipe is missing from $listed',
      );

      await live.client.saveRecipe(
        const Recipe(
          name: 'live-recipe',
          kind: 'prompt',
          mode: 'act',
          prompt: 'Do the live thing.',
        ),
      );
      expect(
        (await live.client.recipes()).map((r) => r.name),
        contains('live-recipe'),
      );

      final copied = await live.client.copyRecipe('live-recipe', 'live-copy');
      expect(copied.name, 'live-copy');
      expect(
        (await live.client.recipes()).map((r) => r.name),
        contains('live-copy'),
      );

      await live.client.deleteRecipe('live-copy');
      await live.client.deleteRecipe('live-recipe');
      expect(
        (await live.client.recipes()).map((r) => r.name),
        isNot(anyOf(contains('live-copy'), contains('live-recipe'))),
        reason: 'a deleted recipe is still listed',
      );
    }, skip: skip);

    test('watches create, list and stop one', () async {
      expect(await live!.client.watches(), isEmpty);

      final started = await live.client.createWatch(
        const WatchCreate(
          spec: WatchSpec(
            name: 'live-watch',
            kind: 'command',
            command: 'true',
            mode: 'notify',
            intervalMs: 60000,
          ),
        ),
      );
      expect(started.id, isNotEmpty, reason: 'a created watch answered no id');
      // A start is a write the control agent receives, so it is asserted
      // there, carrying the spec that was asked for: a route that answered an
      // id proves nothing about the agent the watch runs on.
      final start = await live.waitForCall(
        'session/watch_start',
        control: true,
        containing: 'live-watch',
      );
      expect(
        start,
        contains('"command":"true"'),
        reason: 'the watch reached the agent without the command it runs',
      );
      expect(
        started.agentID,
        isNotEmpty,
        reason: 'a started watch named no agent to stop it on',
      );

      // The list is read after the start, so it pins that the bridge holds the
      // watch it answered for rather than only that it answered.
      expect(
        (await live.client.watches()).map((w) => w.id),
        contains(started.id),
        reason: 'a started watch is not in the list',
      );

      await live.client.stopWatch(started.agentID!, started.id);
      final stop = await live.waitForCall('session/watch_stop', control: true);
      expect(
        stop,
        contains(started.id),
        reason: 'the stop named a watch the start did not',
      );
    }, skip: skip);

    test('review drafts read the draft the fixture holds', () async {
      final bridge = live!;
      final id = bridge.extra('reviewDraft');
      expect(id, isNotEmpty, reason: 'the fixture seeded no review draft');
      expect(
        (await bridge.client.reviewDrafts()).map((d) => d.id),
        contains(id),
        reason: 'the seeded draft is not in the list',
      );
      final read = await bridge.client.reviewDraft(id);
      expect(read.summary, 'One finding on #7');
      expect(
        read.findings.map((f) => f.title),
        contains('Unused parameter'),
        reason: 'the draft decoded but answered no finding',
      );
    }, skip: skip);

    test('editReviewDraft saves the edit and reads it back', () async {
      final bridge = live!;
      final id = bridge.extra('reviewDraft');
      final edited = await bridge.client.editReviewDraft(
        id,
        findings: const [
          Finding(
            id: 'finding-1',
            severity: 'should-fix',
            path: 'main.go',
            line: 12,
            title: 'Unused parameter',
            body: 'Drop it.',
          ),
        ],
        summary: 'The live suite edited this',
      );
      expect(edited.summary, 'The live suite edited this');
      expect(edited.findings.single.severity, 'should-fix');
      expect(
        (await bridge.client.reviewDraft(id)).summary,
        'The live suite edited this',
        reason: 'the edit was accepted but not stored',
      );
    }, skip: skip);

    test('discardReviewDraft drops the draft it names', () async {
      final bridge = live!;
      final id = bridge.extra('reviewDraft');
      await bridge.client.discardReviewDraft(id);
      final read = await bridge.client.reviewDraft(id);
      expect(
        read.status,
        isNot('draft'),
        reason: 'a discarded draft is still a draft',
      );
    }, skip: skip);

    test('ciHistory lists the entry the fixture seeded', () async {
      final bridge = live!;
      final id = bridge.extra('ciHistory');
      expect(id, isNotEmpty, reason: 'the fixture seeded no CI history');
      expect(
        (await bridge.client.ciHistory()).map((h) => h.id),
        contains(id),
        reason: 'the seeded entry is not in the history',
      );
      final entry = await bridge.client.ciHistoryEntry(id);
      expect(entry.check, 'build');
      expect(entry.repoID, 'alpha');
    }, skip: skip);

    test('recentPrompts answers its envelope', () async {
      final recent = await live!.client.recentPrompts();
      expect(recent.prompts, isEmpty);
    }, skip: skip);
  });
}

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
    test('schedules create, list and delete one', () async {
      expect(await live!.client.schedules(), isEmpty);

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
      expect(
        (await live.client.schedules()).map((s) => s.id),
        isNot(contains(created.id)),
        reason: 'a deleted schedule is still listed',
      );
    }, skip: skip);

    test(
      'recipes list the built-in, and save, copy and delete round trip',
      () async {
        final builtin = await live!.client.recipes();
        expect(
          builtin.map((r) => r.name),
          contains('fix-ci'),
          reason: 'the built-in recipe the fixture relies on is missing',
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
        );
      },
      skip: skip,
    );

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
      // The list is the sessions' own report, and the scripted agent reports
      // none, so what this pins is the start's and the stop's answers — where
      // a wrong path or body shows.
      await live.client.stopWatch(started.agentID ?? 'studio', started.id);
    }, skip: skip);

    test('review drafts and the CI history answer their envelopes', () async {
      // No draft and no fixer run exist in the fixture: what this pins is that
      // each route answers the envelope the client decodes, not a bare list.
      expect(await live!.client.reviewDrafts(), isEmpty);
      expect(await live.client.ciHistory(), isEmpty);
    }, skip: skip);

    test('recentPrompts answers its envelope', () async {
      final recent = await live!.client.recentPrompts();
      expect(recent.prompts, isEmpty);
    }, skip: skip);
  });
}

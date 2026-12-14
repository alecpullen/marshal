import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';

import 'live_bridge.dart';

/// The Library — skills, plugins and memory — against the bridge
/// `TestStudioAgainstTheBridge` serves.
///
/// The fixture seeds one skill, one plugin, one memory and one suggestion, so
/// each read asserts them rather than an empty list: an empty answer cannot
/// tell a correct query key from one the bridge ignores. The writes are
/// asserted at the agent, which is where the bridge proxies them.
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  group('library', () {
    test('skills answers the scope it is asked for', () async {
      final skills = await live!.client.skills(scope: 'global');
      expect(
        skills.map((s) => s.name),
        contains('live-skill'),
        reason: 'the seeded skill is not in the global scope: $skills',
      );
    }, skip: skip);

    test('plugins answers the scope it is asked for', () async {
      final plugins = await live!.client.plugins(scope: 'global');
      expect(
        plugins.map((p) => p.name),
        contains('live-plugin'),
        reason: 'the seeded plugin is not in the global scope: $plugins',
      );
    }, skip: skip);

    test('memory answers the project it is asked for', () async {
      // The route refuses a blank project, so this also pins that the query
      // key it reads is the one the client sends.
      final entries = await live!.client.memory(project: live.project);
      expect(
        entries.map((e) => e.id),
        contains(7),
        reason: 'the seeded memory is not in the project\'s memory: $entries',
      );
      expect(entries.first.content, contains('/health'));
    }, skip: skip);

    test('memory suggestions answer the project they are asked for', () async {
      final suggestions = await live!.client.memorySuggestions(
        project: live.project,
      );
      expect(
        suggestions.map((s) => s.memoryID),
        contains(7),
        reason: 'the seeded suggestion is missing: $suggestions',
      );
    }, skip: skip);

    test('previewSkill stages a skill and the agent receives it', () async {
      final preview = await live!.client.previewSkill(
        const SkillStage(
          source: 'https://example.invalid/skill.md',
          scope: 'global',
        ),
      );
      expect(preview.stagingToken, 'stage-live-1');
      // Staging is a write the control agent receives, so it is asserted
      // there, carrying the source that was asked for: an answer that names a
      // token proves nothing about the agent. `global` is not a param — it
      // selects the control session the write goes to, which `control: true`
      // is what pins.
      final params = await live.waitForCall(
        'session/skills_install_preview',
        control: true,
        containing: 'https://example.invalid/skill.md',
      );
      expect(params, contains('"source":"https://example.invalid/skill.md"'));
    }, skip: skip);

    test('discardSkill drops the staged skill at the agent', () async {
      await live!.client.discardSkill('stage-live-1');
      final params = await live.waitForCall(
        'session/skills_install_discard',
        control: true,
      );
      expect(
        params,
        contains('stage-live-1'),
        reason: 'the discard named a token the preview did not',
      );
    }, skip: skip);

    test('promoteMemory widens the memory at the agent', () async {
      await live!.client.promoteMemory(
        7,
        const MemoryPromote(scope: 'global'),
        project: live.project,
      );
      final params = await live.waitForCall(
        'session/memory_promote',
        control: true,
      );
      expect(
        params,
        contains('"scope":"global"'),
        reason: 'the promote named another scope than the one asked for',
      );
    }, skip: skip);
  });
}

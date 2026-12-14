import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';

import 'live_bridge.dart';

/// The hosts and projects calls, against the bridge `TestStudioAgainstTheBridge`
/// serves.
///
/// Each read asserts the seeded project is there, not merely that something
/// decoded: a list that answers a different project than the fixture holds is
/// exactly the fault a scripted fake cannot catch (PR 216).
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  group('hosts and projects', () {
    test('daemon reports the host it is', () async {
      final info = await live!.client.daemon();
      expect(info.version, isNotEmpty);
      expect(info.socket, isNotEmpty);
      expect(
        info.projects,
        contains(live.project),
        reason: 'the seeded project is not among the daemon\'s projects',
      );
    }, skip: skip);

    test('hosts answers the tunnel report', () async {
      final list = await live!.client.hosts();
      // No host is enrolled in the fixture: what this pins is that the route
      // answers the envelope the client decodes, not a bare list.
      expect(list.hosts, isEmpty);
    }, skip: skip);

    test('projects names the seeded project, available', () async {
      final projects = await live!.client.projects();
      final seeded = projects.where((p) => p.root == live.project).toList();
      expect(
        seeded,
        hasLength(1),
        reason:
            'the seeded project ${live.project} is not in ${projects.map((p) => p.root).toList()}',
      );
      expect(seeded.single.available, isTrue);
    }, skip: skip);

    test('newProjectOptions names where a project is put', () async {
      final options = await live!.client.newProjectOptions();
      expect(options.projectsDir, isNotEmpty);
    }, skip: skip);

    test('projectSettings reads the intake repository', () async {
      final version = await live!.client.projectSettings(live.project);
      expect(
        version.settings.intake.repoID,
        live.repo,
        reason:
            'the fixture set the seeded project\'s intake to its repository',
      );
      expect(
        version.etag,
        isNotNull,
        reason: 'a settings read answers the ETag a write of it names',
      );
    }, skip: skip);

    test('projectSettings write reads back, and a stale write is refused '
        'with 412', () async {
      final read = await live!.client.projectSettings(live.project);
      // The bridge's settings route replaces the document whole, so the write
      // is built from what was read: a body naming only its intake would drop
      // every other field — the factory defaults among them — for the three
      // files that run after this one.
      ProjectSettings withLabels(List<String> labels) {
        final json = <String, dynamic>{...read.settings.toJson()};
        final intake = json['intake'];
        json['intake'] = <String, dynamic>{
          ...(intake is Map<String, dynamic>
              ? intake
              : const <String, dynamic>{}),
          'repoId': live.repo,
          'labels': labels,
        };
        return ProjectSettings.fromJson(json);
      }

      final written = await live.client.putProjectSettings(
        live.project,
        withLabels(const ['studio-live']),
        etag: read.etag,
      );
      expect(written.settings.intake.labels, contains('studio-live'));

      final reread = await live.client.projectSettings(live.project);
      expect(
        reread.settings.intake.labels,
        contains('studio-live'),
        reason: 'the write answered but did not persist',
      );
      expect(
        reread.settings.factoryDefaults?.targetBranch,
        'main',
        reason: 'the write dropped the factory defaults the fixture seeded',
      );

      // The ETag the first read named is now stale: the write above moved it.
      await expectLater(
        live.client.putProjectSettings(
          live.project,
          withLabels(const ['studio-live-stale']),
          etag: read.etag,
        ),
        throwsA(isA<BridgeFailure>().having((f) => f.status, 'status', 412)),
      );
      final afterStale = await live.client.projectSettings(live.project);
      expect(
        afterStale.settings.intake.labels,
        isNot(contains('studio-live-stale')),
        reason: 'a refused write changed the document anyway',
      );
    }, skip: skip);

    test('projectDocument round trips under its ETag', () async {
      final document = await live!.client.projectDocument(live.project);
      expect(document.etag, isNotNull);

      final written = await live.client.putProjectDocument(
        live.project,
        document.withAutoFix(true),
      );
      expect(written.etag, isNotNull);

      final reread = await live.client.projectDocument(live.project);
      final automations = reread.json['automations'];
      expect(automations, isA<Map<String, dynamic>>());
      expect((automations as Map<String, dynamic>)['autoFix'], isTrue);
    }, skip: skip);

    test('projectHealth reports the seeded project', () async {
      final health = await live!.client.projectHealth(live.project);
      expect(health.gateRunnable, isNotEmpty);
      expect(health.trust, isNotEmpty);
    }, skip: skip);

    test(
      'factorySettingsVersion names the settings the review shows',
      () async {
        final version = await live!.client.factorySettingsVersion(live.project);
        expect(version, isNotEmpty);
      },
      skip: skip,
    );
  });
}

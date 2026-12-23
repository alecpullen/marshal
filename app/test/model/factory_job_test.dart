import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_job.dart';

import '../support/screens.dart';

/// The work item fixture with its reviewer added: a review turn and the report
/// its round recorded.
FactoryItem _reviewed() {
  final json = reviewingBesideChecksItem().toJson();
  json['title'] = 'R6: Triage and notifications';
  (json['workers'] as List).add({
    'agentId': 'agent-rev',
    'sessionId': 'sess-review',
    'role': 'reviewer',
    'spawnEffectId': 'effect-reviewer',
    'parked': true,
    'subagents': {'enabled': false, 'concurrency': 0},
  });
  json['effects'] = [
    {
      'id': 'effect-reviewer',
      'kind': 'review',
      'status': 'done',
      'workerRole': 'reviewer',
      'round': 1,
      'approvalRevision': 1,
      'expectedHead': '',
      'expectedBase': '',
      'createdAt': '2026-11-17T04:00:00Z',
    },
  ];
  ((json['rounds'] as List).first as Map)['review'] = {
    'operationId': 'effect-reviewer',
    'outcome': 'complete',
    'summary': 'Six nits.',
    'question': '',
    'reason': '',
    'baseSHA': 'base-1',
    'headSHA': 'head-1',
    'baseSha': 'base-1',
    'headSha': 'head-1',
    'inputsAccessible': true,
    'findings': [
      {
        'severity': 'nit',
        'path': 'lib/a.dart',
        'line': 3,
        'title': 'A nit',
        'body': 'One sentence.\nAnd more.',
      },
    ],
  };
  return FactoryItem.fromJson(json);
}

void main() {
  test('names the job from the item, with the round’s findings', () {
    final job = factoryJobOf(_reviewed(), 'local', 'sess-review')!;
    expect(job.title, 'Review R6, round 1');
    expect(job.plan, isNotEmpty);
    expect(job.findings!.single.file, 'lib/a.dart:3');
    expect(job.findings!.single.detail, 'One sentence.');
  });

  test('a session the item does not hold has no job', () {
    expect(factoryJobOf(_reviewed(), 'local', 'sess-other'), isNull);
  });

  test('the heading is made from the severities', () {
    const nit = JobFinding(severity: 'nit', title: 'n');
    const blocking = JobFinding(severity: 'blocking', title: 'b');
    expect(findingsHeading(const [nit, nit]), 'Nothing must be fixed · 2 nits');
    expect(findingsHeading(const [blocking, nit]), '1 must be fixed · 1 nit');
    expect(findingsHeading(const []), 'Nothing must be fixed');
  });
}

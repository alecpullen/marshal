import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';

/// The bridge writes an approval that froze no subagent settings, and a worker
/// that bound none, in the shape they had before those settings existed:
/// without the keys (FactoryApproval.MarshalJSON, FactoryWorker.MarshalJSON in
/// web/bridge/contract). One such record once made the whole factory list
/// undecodable, so the Floor showed nothing but "the bridge sent an answer this
/// Studio cannot read".
void main() {
  Map<String, dynamic> config() => {
    'repoId': 'repo',
    'projectRoot': '/work/repo',
    'hostId': 'local',
    'targetBranch': 'main',
    'workspace': '',
    'native': true,
    'implementerRouting': {'model': 'provider/implementer'},
    'reviewerRouting': {'model': 'provider/reviewer'},
    'reviewerInstructions': '',
    'implementerAuto': false,
    'expectedChecks': [
      {'kind': 'check_run', 'name': 'build', 'appId': 7},
    ],
    'noRequiredCiAcknowledged': false,
    'maxRounds': 5,
    'ciPollSeconds': 15,
    'ciWaitSeconds': 1800,
  };

  test('an approval written without subagent settings decodes', () {
    final approval = FactoryApproval.fromJson({
      'revision': 4,
      'plan': 'plan',
      'spec': 'spec',
      'planHash': 'hash',
      'config': config(),
      'approvedAt': '2026-12-15T12:35:37Z',
    });
    expect(approval.revision, 4);
    expect(approval.implementerSubagents, isNull);
    expect(approval.reviewerSubagents, isNull);
    final json = approval.toJson();
    expect(json.containsKey('implementerSubagents'), isFalse);
    expect(json.containsKey('reviewerSubagents'), isFalse);
  });

  test('an approval that froze subagent settings keeps them', () {
    final approval = FactoryApproval.fromJson({
      'revision': 1,
      'plan': 'plan',
      'spec': 'spec',
      'planHash': 'hash',
      'config': config(),
      'implementerSubagents': {'enabled': true, 'concurrency': 3},
      'reviewerSubagents': {'enabled': false, 'concurrency': 0},
      'approvedAt': '2026-12-15T12:35:37Z',
    });
    expect(approval.implementerSubagents?.enabled, isTrue);
    expect(approval.implementerSubagents?.concurrency, 3);
    expect(approval.reviewerSubagents?.enabled, isFalse);
  });

  test('a worker written without subagent settings decodes', () {
    final worker = FactoryWorker.fromJson({
      'agentId': 'agent',
      'sessionId': 'session',
      'role': 'implementer',
      'spawnEffectId': 'item-1',
      'parked': false,
    });
    expect(worker.agentID, 'agent');
    expect(worker.subagents, isNull);
  });
}

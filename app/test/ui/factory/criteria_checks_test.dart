import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_change.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/checks_tab.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// Acceptance criteria evidence on the Checks tab (design D4): current and
/// stale results, each criterion's mode, the reason when it did not pass, and
/// safe artifact references, kept distinct from the forge's CI checks and the
/// review's findings.
void main() {
  Map<String, dynamic> criterion(String id, String caseID, String mode) => {
    'id': id,
    'assertion': 'the build passes its $id check',
    'profile': 'marshal-prepush',
    'profileDigest': 'sha256:profile-one',
    'caseId': caseID,
    'mode': mode,
  };

  Map<String, dynamic> evidence({
    String id = 'build',
    String caseID = 'prepublish-case',
    String mode = 'required',
    String verdict = 'passed',
    String head = 'head-1',
    String tree = 'tree-1',
    int approvalRevision = 1,
    String environment = 'isolated-checkout/restricted/exec=abc',
    String observedAt = '2026-11-17T09:30:00Z',
    String exitReason = '',
    String diagnostic = '',
    List<String> artifacts = const [],
  }) => {
    'id': id,
    'assertion': 'the build passes its $id check',
    'profile': 'marshal-prepush',
    'profileDigest': 'sha256:profile-one',
    'caseId': caseID,
    'mode': mode,
    'approvalRevision': approvalRevision,
    'baseSha': 'base-1',
    'headSha': head,
    'treeSha': tree,
    'environment': environment,
    'verdict': verdict,
    'exitReason': exitReason,
    'diagnostic': diagnostic,
    'artifacts': artifacts,
    'effectId': 'verify-1',
    'observedAt': observedAt,
  };

  FactoryRound round() => FactoryRound.fromJson({
    'number': 1,
    'approvalRevision': 1,
    'implementEffectId': 'effect-implementer',
    'baseSha': 'base-1',
    'headSha': 'head-1',
    'treeSha': 'tree-1',
    'ci': null,
    'implementation': null,
    'review': FactoryReport.fromJson({
      'operationId': 'effect-reviewer',
      'outcome': 'complete',
      'summary': 'Nothing to fix.',
      'question': '',
      'reason': '',
      'baseSha': 'base-1',
      'headSha': 'head-1',
      'inputsAccessible': true,
      'findings': [],
    }).toJson(),
    'startedAt': '2026-11-17T04:00:00Z',
    'finishedAt': '2026-11-17T04:30:00Z',
  });

  FactoryItem subject({
    List<Map<String, dynamic>> verification = const [],
    FactoryDecision? decision,
  }) => factoryItem(
    id: 'item-1',
    title: 'Draft the intake',
    state: decision == null ? 'checking' : 'needs_input',
    approvals: [
      factoryApproval(
        acceptanceCriteria: [
          criterion('build', 'prepublish-case', 'required'),
          criterion('lint', 'second-case', 'observe'),
        ],
      ),
    ],
    rounds: [round()],
    verification: verification,
    decision: decision,
  );

  testWidgets(
    'acceptance evidence shows current and stale results, mode, reason and safe artifacts',
    (tester) async {
      final item = subject(
        verification: [
          evidence(
            artifacts: ['report.txt', '/etc/passwd', '../escape', 'a b'],
          ),
          evidence(
            head: 'old-head',
            tree: 'old-tree',
            observedAt: '2026-11-17T08:00:00Z',
          ),
          evidence(
            id: 'lint',
            caseID: 'second-case',
            mode: 'observe',
            verdict: 'failed',
            exitReason: 'test_failed',
            diagnostic: 'the lint failed',
            artifacts: ['lint.log'],
          ),
        ],
      );
      await pumpKit(
        tester,
        ChecksTab(item: WorkItemView.of('local', item)),
        width: 900,
        height: 1800,
      );
      // The acceptance section is distinct from CI checks and review findings.
      expect(find.text('CHECKS'), findsOneWidget);
      expect(find.text('ACCEPTANCE'), findsOneWidget);
      expect(find.text('REVIEW'), findsOneWidget);
      expect(find.text('The reviewer found nothing.'), findsOneWidget);
      expect(find.text('No check was observed on this head.'), findsOneWidget);
      expect(find.text('Required · Passed'), findsOneWidget);
      expect(find.text('Required · Passed · stale result'), findsOneWidget);
      expect(find.text('Observe · Failed'), findsOneWidget);
      expect(find.textContaining('test_failed'), findsOneWidget);
      expect(find.textContaining('the lint failed'), findsOneWidget);
      expect(find.text('Artifacts: report.txt'), findsOneWidget);
      expect(find.text('Artifacts: lint.log'), findsOneWidget);
      expect(find.textContaining('/etc/passwd'), findsNothing);
      expect(find.textContaining('../escape'), findsNothing);
      expect(find.textContaining('a b'), findsNothing);
    },
  );

  testWidgets('a verification failure shows its reason and next actions', (
    tester,
  ) async {
    final item = subject(
      verification: [
        evidence(
          verdict: 'failed',
          exitReason: 'test_failed',
          diagnostic: 'the build failed',
        ),
      ],
      decision: FactoryDecision.fromJson({
        'id': 'decision-1',
        'kind': 'verification_failed',
        'question': '',
        'reason':
            'required acceptance criterion "build" expected passed, actual '
            'failed (test_failed); retry verification, resume a repair under '
            'the existing allowance, or revise the criteria through approval',
        'effectId': 'verify-1',
        'createdAt': '2026-11-17T09:40:00Z',
      }),
    );
    await pumpKit(
      tester,
      ChecksTab(item: WorkItemView.of('local', item)),
      width: 900,
      height: 1800,
    );
    expect(find.text('Required · Failed'), findsOneWidget);
    expect(find.textContaining('retry verification'), findsOneWidget);
    expect(
      find.textContaining('revise the criteria through approval'),
      findsOneWidget,
    );
  });

  test('changeWords notices acceptance evidence changes', () {
    final before = subject(verification: [evidence()]);
    final after = subject(
      verification: [evidence(head: 'head-2', tree: 'tree-2')],
    );
    expect(changeWords(before, after), 'The acceptance verification changed.');
    expect(changeWords(before, subject(verification: [evidence()])), isNull);
  });
}

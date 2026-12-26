import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

/// One stop decision of [kind], as the bridge records it.
FactoryDecision stopDecision(String kind) => FactoryDecision.fromJson({
  'id': 'decision-1',
  'kind': kind,
  'question': '',
  'reason': 'the rounds stopped falling',
  'effectId': 'effect-1',
  'createdAt': '2026-11-17T09:40:00Z',
});

/// An item stopped on [kind] with one reviewed round carrying [findings].
FactoryItem stoppedItem({
  String kind = 'not_converging',
  List<ReviewFinding> findings = const [],
  List<FactoryRound>? rounds,
  List<FactoryApproval>? approvals,
  FactoryCI? ci,
}) => factoryItem(
  state: 'needs_input',
  approvals: approvals ?? [factoryApproval()],
  decision: stopDecision(kind),
  rounds:
      rounds ??
      [
        factoryRound(
          review: factoryReview(findings: findings),
          ci: ci ?? factoryCI(),
        ),
      ],
);

void main() {
  test('the open findings are ordered blocking, should-fix, then nit', () {
    final item = stoppedItem(
      findings: [
        factoryFinding(severity: 'nit', title: 'a nit', path: 'lib/n.dart'),
        factoryFinding(severity: 'should-fix', title: 'first should-fix'),
        factoryFinding(severity: 'blocking', title: 'the blocker'),
        factoryFinding(severity: 'should-fix', title: 'second should-fix'),
      ],
    );

    final convergence = convergenceOf(item)!;

    expect(
      [for (final finding in convergence.findings) finding.title],
      ['the blocker', 'first should-fix', 'second should-fix', 'a nit'],
    );
    expect(convergence.findings.first.path, 'lib/a.dart');
    expect(convergence.findings.last.path, 'lib/n.dart');
  });

  test('the trend counts each complete review under the current approval', () {
    final item = stoppedItem(
      rounds: [
        factoryRound(
          number: 1,
          review: factoryReview(
            number: 1,
            findings: [
              factoryFinding(severity: 'should-fix'),
              factoryFinding(severity: 'nit'),
            ],
          ),
        ),
        // A round of an earlier approval is that approval's progress, not
        // this one's, and is not read.
        factoryRound(
          number: 2,
          approvalRevision: 0,
          review: factoryReview(
            number: 2,
            findings: [
              factoryFinding(severity: 'blocking'),
              factoryFinding(severity: 'blocking'),
            ],
          ),
        ),
        factoryRound(
          number: 3,
          review: factoryReview(
            number: 3,
            findings: [
              factoryFinding(severity: 'blocking'),
              factoryFinding(severity: 'should-fix'),
            ],
          ),
        ),
        factoryRound(
          number: 4,
          review: factoryReview(
            number: 4,
            findings: [factoryFinding(severity: 'should-fix')],
          ),
        ),
        // A round that only waited for CI feeds the window nothing.
        factoryRound(number: 5),
      ],
    );

    expect(convergenceOf(item)!.trend, [1, 2, 1]);
  });

  test('a blocking finding is the reason an acceptance is refused', () {
    final convergence = convergenceOf(
      stoppedItem(
        findings: [factoryFinding(severity: 'blocking', title: 'the blocker')],
      ),
    )!;

    expect(convergence.acceptBlocker, blockingFindingOpen);
    expect(convergence.canAccept, isFalse);
  });

  test(
    'checks that have not passed are the reason an acceptance is refused',
    () {
      final convergence = convergenceOf(
        // The review is complete and carries nothing blocking, but the round
        // recorded no CI at all.
        stoppedItem(
          findings: [factoryFinding(severity: 'should-fix')],
          ci: null,
          rounds: [
            factoryRound(
              review: factoryReview(
                findings: [factoryFinding(severity: 'should-fix')],
              ),
            ),
          ],
        ),
      )!;

      expect(convergence.acceptBlocker, checksNotPassed);
      expect(convergence.canAccept, isFalse);
    },
  );

  test('an unreviewed latest round is the reason an acceptance is refused', () {
    // The latest round recorded no review, and an item with no round at all
    // has nothing reviewed to accept either.
    for (final item in [
      stoppedItem(rounds: [factoryRound()]),
      stoppedItem(rounds: const []),
    ]) {
      expect(convergenceOf(item)!.acceptBlocker, latestRoundNotReviewed);
      expect(convergenceOf(item)!.canAccept, isFalse);
    }
  });

  test('an acceptance the bridge would take has no blocker', () {
    final convergence = convergenceOf(
      stoppedItem(
        findings: [factoryFinding(severity: 'should-fix')],
        ci: factoryCI(checks: [factoryCheck()]),
      ),
    )!;

    expect(convergence.acceptBlocker, isNull);
    expect(convergence.canAccept, isTrue);
  });

  test('a capped finding says the severity the reviewer reported', () {
    final convergence = convergenceOf(
      stoppedItem(
        findings: [
          factoryFinding(
            severity: 'nit',
            title: 'capped',
            reportedSeverity: 'should-fix',
          ),
          factoryFinding(severity: 'should-fix', title: 'plain'),
        ],
      ),
    )!;

    expect(
      convergence.findings
          .firstWhere((finding) => finding.title == 'capped')
          .detail,
      'reported as should-fix',
    );
    expect(
      convergence.findings
          .firstWhere((finding) => finding.title == 'plain')
          .detail,
      isEmpty,
      reason: 'the severity is the reviewer\u2019s own',
    );
  });

  test('a not-converging stop has a headline of its own', () {
    final item = stoppedItem(kind: 'not_converging');

    expect(convergenceOf(item), isNotNull);
    expect(threadOfItem('local', item).headline, notConvergingHeadline);
  });

  test('a stop on anything else has no convergence view', () {
    final item = factoryItem(
      state: 'needs_input',
      decision: FactoryDecision.fromJson({
        'id': 'decision-1',
        'kind': 'question',
        'question': 'Which inspection?',
        'reason': '',
        'effectId': 'effect-1',
        'createdAt': '2026-11-17T09:40:00Z',
      }),
    );

    expect(convergenceOf(item), isNull);
    expect(WorkItemView.of('local', item).convergence, isNull);
  });

  test(
    'accept posts the decision it answers and the person\u2019s reason',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [factoryItem(id: 'item-1')],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/commands',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'item': factoryItem(id: 'item-1', version: 2).toJson(),
          }),
        ),
      );

      final item = await factory.accept(
        'local',
        'item-1',
        'decision-1',
        'ship the known finding',
      );

      expect(item.version, 2);
      final post = fixture
          .requests('local')
          .lastWhere((request) => request.method == 'POST');
      final body = jsonDecode(post.body) as Map<String, dynamic>;
      expect(body['kind'], 'accept');
      expect(body['decisionId'], 'decision-1');
      expect(body['reason'], 'ship the known finding');
      expect(body['expectedVersion'], 1, reason: 'the version on screen');
    },
  );

  test('accept surfaces a conflict in the bridge\u2019s own words', () async {
    const reason =
        'the review carries a blocking finding a repair has to answer';
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.bridges['local']!
      ..reply(
        'POST',
        '/api/factory/items/item-1/commands',
        FakeReply(
          409,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({'error': reason, 'code': 'conflict'}),
        ),
      )
      ..reply(
        'GET',
        '/api/factory/items/item-1',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'item': factoryItem(id: 'item-1', version: 2).toJson(),
          }),
        ),
      );

    await expectLater(
      factory.accept('local', 'item-1', 'decision-1', 'ship it'),
      throwsA(
        isA<BridgeFailure>().having(
          (failure) => failure.message,
          'message',
          'The review carries a blocking finding a repair has to answer.',
        ),
      ),
    );
    expect(
      factory.byId('local', 'item-1')?.version,
      2,
      reason: 'the item is read again even though the reason is thrown',
    );
    expect(
      factory.conflictOf('local', 'item-1'),
      isNull,
      reason:
          'the refusal is the caller\u2019s error, not the store\u2019s record',
    );
  });

  test('a raised nit is first and says how sure', () {
    final item = stoppedItem(
      findings: [
        factoryFinding(severity: 'nit', title: 'first nit'),
        factoryFinding(severity: 'should-fix', title: 'a fault'),
        factoryFinding(severity: 'nit', title: 'second nit'),
      ],
    );
    final secondLook = FactorySecondLook.fromJson({
      'mode': 'on',
      'round': 1,
      'nits': [
        {'index': 2, 'title': 'second nit', 'serious': 0.89, 'raised': true},
        {'index': 0, 'title': 'first nit', 'serious': 0.2, 'raised': false},
      ],
    });

    final convergence = convergenceOf(item, secondLook: secondLook)!;

    expect(
      [for (final finding in convergence.findings) finding.title],
      ['a fault', 'second nit', 'first nit'],
    );
    expect(convergence.findings[1].concern, 0.89);
    expect(convergence.findings[2].concern, isNull);
    expect(convergence.secondLookMode, 'on');
  });

  test('record only names them in one line', () {
    final item = stoppedItem(
      findings: [
        factoryFinding(severity: 'nit', title: 'first nit'),
        factoryFinding(severity: 'nit', title: 'second nit'),
      ],
    );
    final secondLook = FactorySecondLook.fromJson({
      'mode': 'record',
      'round': 1,
      'nits': [
        {'index': 1, 'title': 'second nit', 'serious': 0.91, 'raised': true},
      ],
    });

    final convergence = convergenceOf(item, secondLook: secondLook)!;

    expect(convergence.secondLookMode, 'record');
    expect(convergence.raisedTitles, ['second nit']);
    expect(
      convergence.findings.every((finding) => finding.concern == null),
      isTrue,
    );
  });

  test('no answer shows nothing', () {
    final item = stoppedItem(
      findings: [factoryFinding(severity: 'nit', title: 'a nit')],
    );

    final absent = convergenceOf(item)!;
    expect(absent.secondLookMode, isEmpty);
    expect(absent.raisedTitles, isEmpty);
    expect(absent.findings.single.concern, isNull);

    final stale = convergenceOf(
      item,
      secondLook: FactorySecondLook.fromJson({
        'mode': 'on',
        'round': 9,
        'nits': [
          {'index': 0, 'title': 'a nit', 'serious': 0.95, 'raised': true},
        ],
      }),
    )!;
    expect(stale.findings.single.concern, isNull);
  });
}

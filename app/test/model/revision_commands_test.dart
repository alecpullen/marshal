import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/factory_store.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

/// The plan change the person decides on (plan change review plan, task 3):
/// each command names the exact proposal, version and candidate the person
/// read, so the bridge refuses a decision made against a proposal that moved.
void main() {
  /// A host whose one item carries the plan change the person is deciding.
  Future<(ModelFixture, FactoryStore)> started() async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1', state: 'ready')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    // The bridge answers a command with the item as the command left it.
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'item': factoryItem(id: 'item-1', state: 'ready').toJson(),
        }),
      ),
    );
    return (fixture, factory);
  }

  /// The body of the last command the store posted.
  Map<String, dynamic> lastCommand(ModelFixture fixture) {
    final post = fixture
        .requests('local')
        .lastWhere((request) => request.method == 'POST');
    return jsonDecode(post.body) as Map<String, dynamic>;
  }

  test(
    'authorize names the proposal, the base and the chosen routing',
    () async {
      final (fixture, factory) = await started();

      await factory.authorizeRevision(
        'local',
        'item-1',
        proposalId: 'rev-1',
        proposalVersion: 3,
        baseRevision: 1,
        baseHash: 'hash-1',
        candidateHash: 'candidate-rev-1',
        routing: 'follow_up',
        strategy: 'hold',
      );

      final body = lastCommand(fixture);
      expect(body['kind'], 'revision_authorize');
      final revision = body['revision'] as Map<String, dynamic>;
      // The id and the version the person read: a proposal that has moved is
      // refused rather than authorized on a stale read.
      expect(revision['proposalId'], 'rev-1');
      expect(revision['proposalVersion'], 3);
      // The approved revision and hash the candidate was written against, and
      // the hash binding its exact bytes.
      expect(revision['baseRevision'], 1);
      expect(revision['baseHash'], 'hash-1');
      expect(revision['candidateHash'], 'candidate-rev-1');
      // The routing and the strategy the person chose, not the default.
      expect(revision['routing'], 'follow_up');
      expect(revision['strategy'], 'hold');
    },
  );

  test('reject and withdraw name the proposal they close', () async {
    final (fixture, factory) = await started();

    await factory.rejectRevision(
      'local',
      'item-1',
      proposalId: 'rev-1',
      proposalVersion: 3,
    );
    var body = lastCommand(fixture);
    expect(body['kind'], 'revision_reject');
    var revision = body['revision'] as Map<String, dynamic>;
    expect(revision['proposalId'], 'rev-1');
    expect(revision['proposalVersion'], 3);

    await factory.withdrawRevision(
      'local',
      'item-1',
      proposalId: 'rev-1',
      proposalVersion: 3,
    );
    body = lastCommand(fixture);
    expect(body['kind'], 'revision_supersede');
    revision = body['revision'] as Map<String, dynamic>;
    expect(revision['proposalId'], 'rev-1');
    expect(revision['proposalVersion'], 3);
  });
}

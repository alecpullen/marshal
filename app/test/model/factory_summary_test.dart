import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

const _plan =
    '# Plan\n\nBuild it carefully.\n\n## Task 1\nOne.\n## Task 2\nTwo.\n';

/// An item that has run [rounds] rounds, every one with a review.
FactoryItem longRunning(
  String id, {
  int rounds = 6,
  String state = 'reviewing',
  String? priority,
}) => factoryItem(
  id: id,
  state: state,
  plan: _plan,
  priority: priority,
  rounds: [
    for (var n = 1; n <= rounds; n++)
      factoryRound(
        number: n,
        ci: factoryCI(headSHA: 'head-$n', checks: [factoryCheck()]),
        review: factoryReview(number: n),
      ),
  ],
  approvals: [
    FactoryApproval.fromJson({
      'revision': 1,
      'plan': _plan,
      'spec': 'Ship it.',
      'planHash': 'hash',
      'config': factoryItem().draft.config.toJson(),
      'implementerSubagents': {'enabled': false, 'concurrency': 0},
      'reviewerSubagents': {'enabled': false, 'concurrency': 0},
      'approvedAt': '2026-11-17T09:05:00Z',
    }),
  ],
);

List<String> detailReads(ModelFixture fixture) => [
  for (final request in fixture.requests('local'))
    if (RegExp(r'^/api/factory/items/[^/?]+$').hasMatch(request.uri))
      request.uri,
];

void main() {
  group('the summary list', () {
    test('is what the client asks for, and reads as items', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [longRunning('item-1', rounds: 6, priority: 'urgent')],
        ),
      ]);
      final client = fixture.registry.hosts.single.client;

      final read = await client.factoryItemSummaries();

      expect(
        fixture.requests('local').map((r) => r.uri),
        contains('/api/factory/items?view=summary'),
      );
      final item = read.items.single;
      expect(
        item.priority,
        'urgent',
        reason: 'a list read can arrive before the status route has',
      );
      expect(item.rounds, hasLength(6), reason: 'the count is the truth');
      expect(item.rounds.last.number, 6);
      expect(item.rounds.last.review?.outcome, 'complete');
      expect(
        item.rounds.first.headSHA,
        isEmpty,
        reason: 'earlier rounds are placeholders',
      );
      expect(item.approvals.single.revision, 1);
      expect(item.draft.plan, contains('## Task 2'));
      expect(item.draft.spec, isEmpty);
    });

    test('asks for closed items when the view that shows them asks', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', factoryItems: [longRunning('item-1')]),
      ]);
      final client = fixture.registry.hosts.single.client;

      await client.factoryItemSummaries(includeClosed: true);

      expect(
        fixture.requests('local').map((r) => r.uri),
        contains('/api/factory/items?view=summary&include=closed'),
      );
    });

    test(
      'names the last validator and treats a 304 as nothing changed',
      () async {
        final fixture = await ModelFixture.start([
          FixtureHost(name: 'local', factoryItems: [longRunning('item-1')]),
        ]);
        final bridge = fixture.bridges['local']!;
        final client = fixture.registry.hosts.single.client;
        bridge.reply(
          'GET',
          '/api/factory/items',
          FakeReply(
            200,
            headers: const {
              'content-type': 'application/json',
              'etag': 'W/"abc"',
            },
            body: jsonEncode({
              'items': [factorySummaryJson(longRunning('item-1'))],
            }),
          ),
        );

        final first = await client.factoryItemSummaries();
        expect(first.etag, 'W/"abc"');
        expect(first.unchanged, isFalse);

        bridge.reply('GET', '/api/factory/items', const FakeReply(304));
        final second = await client.factoryItemSummaries(etag: first.etag);
        expect(second.unchanged, isTrue);
        expect(second.items, isEmpty);
        expect(
          fixture.requests('local').last.headers['if-none-match'],
          'W/"abc"',
        );
        expect(
          fixture.requests('local').first.headers.containsKey('if-none-match'),
          isFalse,
          reason: 'the first read names no validator',
        );
      },
    );

    test('closed items come in pages, newest first', () async {
      final fixture = await ModelFixture.start([FixtureHost(name: 'local')]);
      final client = fixture.registry.hosts.single.client;
      fixture.serve('local', '/api/factory/items', {
        'items': [
          factorySummaryJson(longRunning('c-2', state: 'closed')),
          factorySummaryJson(longRunning('c-1', state: 'closed')),
        ],
        'nextBefore': '1:c-1',
        'total': 3,
      });

      final page = await client.factoryClosedItems(before: '9:c-3', limit: 2);

      expect(page.items.map((i) => i.id), ['c-2', 'c-1']);
      expect(page.nextBefore, '1:c-1');
      expect(page.total, 3);
      expect(
        fixture
            .requests('local')
            .where((r) => r.uri.startsWith('/api/factory/items?'))
            .last
            .uri,
        '/api/factory/items?view=summary&state=closed&limit=2&before=9%3Ac-3',
      );
    });

    test('one item that cannot be read is carried beside the others', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', factoryItems: [longRunning('item-1')]),
      ]);
      fixture.serve('local', '/api/factory/items', {
        'items': [
          factorySummaryJson(longRunning('item-1')),
          // Missing the item fields FactoryItem.fromJson casts: one bad
          // record once made the whole list undecodable and emptied the Floor.
          {'id': 'item-2', 'title': 'Legacy approval', 'state': 'implementing'},
        ],
      });
      final client = fixture.registry.hosts.single.client;

      final read = await client.factoryItemSummaries();

      expect(read.items.map((item) => item.id), ['item-1']);
      expect(read.unreadable, hasLength(1));
      final bad = read.unreadable.single;
      expect(bad.id, 'item-2');
      expect(bad.title, 'Legacy approval');
      expect(bad.error, isNotEmpty);
    });

    test('a list without a bad item has no unreadable entry', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', factoryItems: [longRunning('item-1')]),
      ]);
      final client = fixture.registry.hosts.single.client;

      final read = await client.factoryItemSummaries();

      expect(read.items.map((item) => item.id), ['item-1']);
      expect(read.unreadable, isEmpty);
    });

    test('a closed page carries its unreadable item too', () async {
      final fixture = await ModelFixture.start([FixtureHost(name: 'local')]);
      final client = fixture.registry.hosts.single.client;
      fixture.serve('local', '/api/factory/items', {
        'items': [
          factorySummaryJson(longRunning('c-1', state: 'closed')),
          {'id': 'c-2', 'title': 'Old item'},
        ],
        'nextBefore': '',
        'total': 2,
      });

      final page = await client.factoryClosedItems();

      expect(page.items.map((item) => item.id), ['c-1']);
      expect(page.unreadable.single.id, 'c-2');
      expect(page.unreadable.single.title, 'Old item');
      expect(page.unreadable.single.error, isNotEmpty);
    });

    test('the whole list decodes each item on its own', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', factoryItems: [longRunning('item-1')]),
      ]);
      fixture.serve('local', '/api/factory/items', {
        'items': [
          longRunning('item-1').toJson(),
          {'id': 'item-2', 'title': 'Not readable'},
        ],
      });
      final client = fixture.registry.hosts.single.client;

      final listed = await client.factoryItems();

      expect(listed.map((item) => item.id), ['item-1']);
    });
  });

  group('the store', () {
    test('loads the Floor from summaries alone', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [
            longRunning('item-1', rounds: 5),
            longRunning('item-2', rounds: 9, state: 'implementing'),
            longRunning('item-3', rounds: 2, state: 'closed'),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);

      await factory.refresh('local');

      expect(
        detailReads(fixture),
        isEmpty,
        reason: 'no item was fetched whole',
      );
      expect(factory.items(host: 'local').map((item) => item.id), [
        'item-1',
        'item-2',
      ], reason: 'closed work is not in the list');
      expect(factory.isFull('local', 'item-1'), isFalse);
      final floor = buildFloorModel(
        items: [
          for (final item in factory.items(host: 'local'))
            (host: 'local', item: item),
        ],
        independentAgents: const [],
        hosts: const [],
        needsYouCount: 0,
        readyPullCount: 0,
      );
      final orders = {for (final o in floor.allOrders) o.item.id: o};
      expect(orders.keys, {'item-1', 'item-2'});
      expect(orders['item-2']!.progressLabel, 'Round 9');
    });

    test('an unreadable item is carried beside the readable ones', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', factoryItems: [longRunning('item-1')]),
      ]);
      fixture.serve('local', '/api/factory/items', {
        'items': [
          factorySummaryJson(longRunning('item-1')),
          {'id': 'item-2', 'title': 'Legacy approval'},
        ],
      });
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);

      await factory.refresh('local');

      expect(factory.items(host: 'local').map((item) => item.id), ['item-1']);
      expect(factory.failure('local'), isNull);
      final bad = factory.unreadable('local').single;
      expect(bad.id, 'item-2');
      expect(bad.title, 'Legacy approval');
      expect(bad.error, isNotEmpty);
    });

    test('opening an item fetches exactly that item', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [
            longRunning('item-1', rounds: 5),
            longRunning('item-2', rounds: 7),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      expect(factory.byId('local', 'item-2')!.draft.spec, isEmpty);

      factory.open('local', 'item-2');
      await eventually(() => factory.isFull('local', 'item-2'));

      expect(detailReads(fixture), ['/api/factory/items/item-2']);
      expect(
        factory.byId('local', 'item-2')!.draft.spec,
        'Ship the work item thread.',
      );
      expect(factory.isFull('local', 'item-1'), isFalse);

      factory.close('local', 'item-2');
    });

    test(
      'an open item refreshes whole and the rest refresh as summaries',
      () async {
        final fixture = await ModelFixture.start([
          FixtureHost(
            name: 'local',
            factoryItems: [
              longRunning('item-1', rounds: 3),
              longRunning('item-2', rounds: 3),
            ],
          ),
        ]);
        final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
        addTearDown(factory.dispose);
        await factory.refresh('local');
        factory.open('local', 'item-1');
        await eventually(() => factory.isFull('local', 'item-1'));

        // Both items move on a version; the list says so as summaries.
        final newer = [
          for (final id in ['item-1', 'item-2'])
            factoryItem(
              id: id,
              state: 'reviewing',
              plan: _plan,
              version: 2,
              rounds: longRunning(id, rounds: 4).rounds,
            ),
        ];
        fixture.serve('local', '/api/factory/items', {
          'items': [for (final i in newer) factorySummaryJson(i)],
        });
        fixture.serve('local', '/api/factory/items/item-1', {
          'item': newer.first.toJson(),
        });
        await factory.refresh('local');
        await eventually(
          () =>
              factory.byId('local', 'item-1')!.version == 2 &&
              factory.isFull('local', 'item-1'),
        );

        expect(detailReads(fixture), [
          '/api/factory/items/item-1',
          '/api/factory/items/item-1',
        ], reason: 'only the open item was read whole, again');
        expect(factory.byId('local', 'item-2')!.version, 2);
        expect(factory.isFull('local', 'item-2'), isFalse);
        factory.close('local', 'item-1');
      },
    );

    test(
      'a change to an item nobody opened reads the list, not the item',
      () async {
        final fixture = await ModelFixture.start([
          FixtureHost(
            name: 'local',
            factoryItems: [longRunning('item-1'), longRunning('item-2')],
          ),
        ]);
        final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
        addTearDown(factory.dispose);
        await factory.refresh();
        final lists = fixture
            .requests('local')
            .where((r) => r.uri.startsWith('/api/factory/items?'))
            .length;
        fixture.serve('local', '/api/factory/items', {
          'items': [
            factorySummaryJson(longRunning('item-1')),
            factorySummaryJson(
              factoryItem(
                id: 'item-2',
                state: 'ready',
                version: 2,
                plan: _plan,
              ),
            ),
          ],
        });

        fixture.delta('local', {
          'kind': 'factory_item',
          'itemId': 'item-2',
          'version': 2,
        });
        await eventually(() => factory.byId('local', 'item-2')?.version == 2);

        expect(detailReads(fixture), isEmpty);
        expect(
          fixture
              .requests('local')
              .where((r) => r.uri.startsWith('/api/factory/items?'))
              .length,
          greaterThan(lists),
        );
      },
    );

    test('a poll names the last list and keeps it when the bridge says nothing changed', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(name: 'local', factoryItems: [longRunning('item-1')]),
      ]);
      final bridge = fixture.bridges['local']!;
      bridge.reply(
        'GET',
        '/api/factory/items',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json', 'etag': 'W/"v1"'},
          body: jsonEncode({
            'items': [factorySummaryJson(longRunning('item-1'))],
          }),
        ),
      );
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      final held = factory.byId('local', 'item-1');
      var notified = 0;
      factory.addListener(() => notified++);

      bridge.reply('GET', '/api/factory/items', const FakeReply(304));
      await factory.refresh('local');

      final lists = fixture
          .requests('local')
          .where((r) => r.uri.startsWith('/api/factory/items?'))
          .toList();
      expect(lists, hasLength(2));
      expect(lists.last.headers['if-none-match'], 'W/"v1"');
      expect(factory.byId('local', 'item-1'), same(held));
      expect(factory.failure('local'), isNull);
      expect(
        notified,
        lessThanOrEqualTo(2),
        reason: 'only the derived routes redraw',
      );
    });
  });
}

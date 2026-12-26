import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';

import '../support/outline.dart';
import 'support.dart';

void main() {
  test('a fresh answer is not asked for again', () async {
    var clock = DateTime.utc(2026, 11, 17, 9);
    final item = factoryItem(version: 1);
    final factory = OutlineTestFactory({('local', 'item-1'): item})
      ..onRead = (host, id) async => outlineOverview();
    addTearDown(factory.dispose);
    final reader = outlineReader(factory, now: () => clock);
    addTearDown(reader.dispose);

    await reader.want('local', 'item-1');
    expect(factory.reads, hasLength(1));
    expect(reader.of('local', 'item-1')?.goal, 'Ship the outline');

    await reader.want('local', 'item-1');
    expect(factory.reads, hasLength(1));

    clock = clock.add(const Duration(seconds: 30));
    await reader.want('local', 'item-1');
    expect(factory.reads, hasLength(2));
  });

  test('a changed item is read again', () async {
    var clock = DateTime.utc(2026, 11, 17, 9);
    final factory = OutlineTestFactory({
      ('local', 'item-1'): factoryItem(version: 1),
    })..onRead = (host, id) async => outlineOverview();
    addTearDown(factory.dispose);
    final reader = outlineReader(factory, now: () => clock);
    addTearDown(reader.dispose);

    await reader.want('local', 'item-1');
    expect(factory.reads, hasLength(1));
    factory.held[('local', 'item-1')] = factoryItem(version: 2);
    await reader.want('local', 'item-1');
    expect(factory.reads, hasLength(2));
  });

  test('a host without overviews is asked once', () async {
    final factory = OutlineTestFactory({
      ('old', 'item-1'): factoryItem(version: 1),
      ('old', 'item-2'): factoryItem(id: 'item-2', version: 1),
    })..onRead = (host, id) async => null;
    addTearDown(factory.dispose);
    final reader = outlineReader(factory);
    addTearDown(reader.dispose);

    await reader.want('old', 'item-1');
    await reader.want('old', 'item-2');
    expect(factory.reads, [('old', 'item-1')]);
    expect(reader.of('old', 'item-1'), isNull);
  });

  test('a failure is dropped and the next want asks again', () async {
    var attempts = 0;
    final factory =
        OutlineTestFactory({('local', 'item-1'): factoryItem(version: 1)})
          ..onRead = (host, id) async {
            attempts++;
            if (attempts == 1) throw StateError('the bridge is away');
            return outlineOverview();
          };
    addTearDown(factory.dispose);
    final reader = outlineReader(factory);
    addTearDown(reader.dispose);

    await reader.want('local', 'item-1');
    expect(reader.of('local', 'item-1'), isNull);
    await reader.want('local', 'item-1');
    expect(attempts, 2);
    expect(reader.of('local', 'item-1')?.goal, 'Ship the outline');
  });

  test('two wants at once make one read', () async {
    final pending = Completer<FactoryItemOverview?>();
    final factory = OutlineTestFactory({
      ('local', 'item-1'): factoryItem(version: 1),
    })..onRead = (host, id) => pending.future;
    addTearDown(factory.dispose);
    final reader = outlineReader(factory);
    addTearDown(reader.dispose);

    final first = reader.want('local', 'item-1');
    final second = reader.want('local', 'item-1');
    expect(factory.reads, hasLength(1));
    pending.complete(outlineOverview());
    await Future.wait([first, second]);
    expect(factory.reads, hasLength(1));
    expect(reader.of('local', 'item-1')?.goal, 'Ship the outline');
  });

  test('it keeps fifty', () async {
    final items = <(String, String), FactoryItem>{};
    for (var i = 0; i < 51; i++) {
      items[('local', 'item-$i')] = factoryItem(id: 'item-$i', version: 1);
    }
    final factory = OutlineTestFactory(items)
      ..onRead = (host, id) async =>
          outlineOverview(itemID: id, goal: 'Goal for $id');
    addTearDown(factory.dispose);
    final reader = outlineReader(factory);
    addTearDown(reader.dispose);

    for (var i = 0; i < 51; i++) {
      await reader.want('local', 'item-$i');
    }
    expect(reader.of('local', 'item-0'), isNull);
    expect(reader.of('local', 'item-1'), isNotNull);
    expect(reader.of('local', 'item-50'), isNotNull);
  });

  test('a late answer after dispose notifies nobody', () async {
    final pending = Completer<FactoryItemOverview?>();
    final factory = OutlineTestFactory({
      ('local', 'item-1'): factoryItem(version: 1),
    })..onRead = (host, id) => pending.future;
    addTearDown(factory.dispose);
    final reader = outlineReader(factory);
    var notified = 0;
    reader.addListener(() => notified++);
    final wanted = reader.want('local', 'item-1');
    reader.dispose();
    pending.complete(outlineOverview());
    await wanted;
    expect(notified, 0);
    expect(reader.of('local', 'item-1'), isNull);
  });
}

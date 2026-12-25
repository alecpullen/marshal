import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

/// An approval as the bridge sends it, its config naming [pool].
Map<String, dynamic> _approvalJson(int revision, String pool) {
  final json = factoryApproval(revision: revision).toJson();
  return {
    ...json,
    'config': {
      ...(json['config'] as Map<String, dynamic>),
      'implementerPool': pool,
    },
  };
}

/// An item whose draft names [draftPool] and whose approvals name [approved],
/// oldest first.
FactoryItem _itemWith({
  String? draftPool,
  List<String> approved = const [],
  Map<String, dynamic>? pinnedRoute,
}) {
  final json = factoryItem().toJson();
  final draft = Map<String, dynamic>.from(json['draft'] as Map);
  draft['config'] = {
    ...(draft['config'] as Map<String, dynamic>),
    'implementerPool': draftPool,
    'implementerRouting': pinnedRoute,
  };
  json['draft'] = draft;
  json['approvals'] = [
    for (final (i, pool) in approved.indexed) _approvalJson(i + 1, pool),
  ];
  return FactoryItem.fromJson(json);
}

void main() {
  group('the implementer pool an item shows', () {
    test('the latest approval names it, else the draft, else none', () {
      String poolOf(FactoryItem item) =>
          WorkItemView.of('local', item).implementerPool;
      expect(
        poolOf(
          _itemWith(draftPool: 'draft-pool', approved: ['first', 'latest']),
        ),
        'latest',
      );
      expect(poolOf(_itemWith(draftPool: 'draft-pool')), 'draft-pool');
      expect(poolOf(_itemWith()), isEmpty);
    });

    test(
      'a pinned item names no pool to order by, so its menu stays plain',
      () {
        final pinned = _itemWith(
          draftPool: 'draft-pool',
          pinnedRoute: {'model': 'openscale.so/deepseek-v4.1-flash'},
        );
        final view = WorkItemView.of('local', pinned);
        expect(view.implementerPinned, isTrue);
        expect(view.implementerPool, 'draft-pool');
        expect(view.ordersPool, isEmpty);

        final free = WorkItemView.of(
          'local',
          _itemWith(draftPool: 'draft-pool'),
        );
        expect(free.implementerPinned, isFalse);
        expect(free.ordersPool, 'draft-pool');
      },
    );
  });
}

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_model.dart';

import 'support.dart';

FactoryItem _item({
  String host = 'strix',
  String? headSHA,
  bool published = true,
  List<Map<String, dynamic>> effects = const [],
  List<Map<String, dynamic>> workers = const [],
  String project = '/home/u/alpha',
  bool native = true,
  String workspace = '',
}) {
  final base = factoryItem(id: 'wo-1', project: project).toJson();
  final draft = Map<String, dynamic>.from(base['draft'] as Map);
  final config = Map<String, dynamic>.from(draft['config'] as Map);
  config['native'] = native;
  config['workspace'] = workspace;
  draft['config'] = config;
  base['draft'] = draft;
  final round = factoryRound(number: 1).toJson();
  round['headSha'] = published ? (headSHA ?? 'abc123def456') : '';
  return FactoryItem.fromJson({
    ...base,
    'placement': {
      'instanceId': 'inst-$host',
      'name': host,
      'at': '2026-12-20T09:00:00Z',
    },
    'rounds': [round],
    'effects': effects,
    'workers': workers,
  });
}

FactoryHostCapacity _capacity(
  String host, {
  List<String> projects = const ['/home/u/alpha'],
  List<String> workspaces = const [],
  int freeSlots = 2,
}) => FactoryHostCapacity.fromJson({
  'host': host,
  'slotLimit': 4,
  'freeSlots': freeSlots,
  'diskKnown': true,
  'freeDisk': 12 * 1024 * 1024 * 1024,
  'memoryAvailable': 8 * 1024 * 1024 * 1024,
  'projects': projects,
  'workspaces': workspaces,
  'observedAt': '2026-12-20T10:00:00Z',
});

void main() {
  test('an item can move when it is placed, published and idle', () {
    expect(factoryItemCanMove(_item()), isTrue);

    // Not placed: there is no host to move it from.
    final unplaced = FactoryItem.fromJson({
      ..._item().toJson(),
      'placement': null,
    });
    expect(factoryItemCanMove(unplaced), isFalse);

    // Its latest round is not published yet.
    expect(factoryItemCanMove(_item(published: false)), isFalse);

    // A worker is running: a move waits for it to finish.
    expect(
      factoryItemCanMove(
        _item(
          workers: [
            {
              'agentId': 'a-1',
              'sessionId': 's-1',
              'role': 'implementer',
              'spawnEffectId': 'spawn-1',
              'parked': false,
              'host': 'strix',
            },
          ],
        ),
      ),
      isFalse,
    );
    // A parked worker holds no runtime, so the item can move.
    expect(
      factoryItemCanMove(
        _item(
          workers: [
            {
              'agentId': 'a-1',
              'sessionId': 's-1',
              'role': 'implementer',
              'spawnEffectId': 'spawn-1',
              'parked': true,
              'host': 'strix',
            },
          ],
        ),
      ),
      isTrue,
    );

    // A step in flight keeps it where it is.
    expect(
      factoryItemCanMove(
        _item(effects: [factoryEffect('implement').toJson()]),
      ),
      isFalse,
    );
  });

  test('the move lists the hosts whose report admits the item', () {
    final item = _item();
    final targets = factoryMoveTargets(
      item: item,
      hostCapacities: [
        // The host it is placed on is never a target.
        _capacity('strix'),
        _capacity('mac'),
        // A host that does not name the item's project does not admit it.
        _capacity('box', projects: const ['/home/u/other']),
        // A host that answered no capacity at all is left out rather than
        // offered.
        _capacity('ghost', projects: const []),
      ],
    );
    expect(targets, ['mac']);
  });

  test('a host without the workspace the item needs is not a target', () {
    final item = _item(native: false, workspace: 'node');
    final targets = factoryMoveTargets(
      item: item,
      hostCapacities: [
        _capacity('mac', workspaces: const []),
        _capacity('mac2', workspaces: const ['node']),
      ],
    );
    expect(targets, ['mac2']);
    // In native mode a host needs no workspace, so both admit the item.
    final native = factoryMoveTargets(
      item: _item(native: true, workspace: 'node'),
      hostCapacities: [
        _capacity('mac', workspaces: const []),
        _capacity('mac2', workspaces: const ['node']),
      ],
    );
    expect(native, ['mac', 'mac2']);
  });
}

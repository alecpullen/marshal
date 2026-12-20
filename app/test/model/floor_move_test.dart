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
  int freeDisk = 12 * 1024 * 1024 * 1024,
  bool diskKnown = true,
  int memoryAvailable = 8 * 1024 * 1024 * 1024,
  String observedAt = '2026-12-20T10:00:00Z',
}) => FactoryHostCapacity.fromJson({
  'host': host,
  'slotLimit': 4,
  'freeSlots': freeSlots,
  'diskKnown': diskKnown,
  'freeDisk': freeDisk,
  'memoryAvailable': memoryAvailable,
  'projects': projects,
  'workspaces': workspaces,
  'observedAt': observedAt,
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
      factoryItemCanMove(_item(effects: [factoryEffect('implement').toJson()])),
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

  test('a host the bridge would refuse is not a target', () {
    final now = DateTime.utc(2026, 12, 20, 10, 1);
    // Every report but the stale one is fresh, so each host is refused by
    // its own arm rather than by the cadence.
    const fresh = '2026-12-20T10:00:50Z';
    final targets = factoryMoveTargets(
      item: _item(),
      hostCapacities: [
        // The host the home cannot reach admits nothing new.
        _capacity('mac', observedAt: fresh),
        // A report older than the bridge's cadence is unknown capacity.
        _capacity('old', observedAt: '2026-12-20T10:00:00Z'),
        // Below its disk floor a host runs no lane.
        _capacity('disk', freeDisk: -1, observedAt: fresh),
        // Under its memory floor a host runs no lane.
        _capacity(
          'memory',
          memoryAvailable: 512 * 1024 * 1024,
          observedAt: fresh,
        ),
        // A fresh report naming the item's project admits it.
        _capacity('mac2', observedAt: fresh),
      ],
      hostUnreachable: {'mac': DateTime.utc(2026, 12, 20, 9, 30)},
      now: now,
    );
    expect(targets, ['mac2']);
    // The home's own memory floor is what the memory arm is read against.
    expect(
      factoryMoveTargets(
        item: _item(),
        hostCapacities: [
          _capacity(
            'mac',
            memoryAvailable: 1536 * 1024 * 1024,
            observedAt: '2026-12-20T10:00:50Z',
          ),
        ],
        now: now,
        memoryFloor: 2 << 30,
      ),
      isEmpty,
    );
  });

  test('an item with no project is admitted only by a host naming one', () {
    final item = _item(project: '');
    expect(
      factoryMoveTargets(
        item: item,
        hostCapacities: [
          // A report naming no project at all lacks the item's project.
          _capacity('ghost', projects: const []),
          _capacity('mac'),
        ],
      ),
      ['mac'],
    );
  });
}

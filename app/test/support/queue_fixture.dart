/// The 45-item queue fixture, shaped like strix's queue on 14 December
/// (factory queue page D3): 25 roots, of which 11 are linked to nothing, and
/// 20 orders standing on them in three columns.
///
/// Kept in one place so the layout model's tests and the screen registry's
/// fixtures draw the same queue.
library;

/// One order of the fixture: its place in the queue is its place in the list.
class QueueFixtureOrder {
  const QueueFixtureOrder(
    this.id,
    this.title, {
    this.needs = const [],
    this.notAlongside = const [],
    this.lane = false,
    this.state = 'queued',
  });

  final String id;
  final String title;
  final List<String> needs;
  final List<String> notAlongside;

  /// Whether it holds a lane now.
  final bool lane;

  /// Its state, as the bridge reports it.
  final String state;

  /// Why the scheduler holds it back, as the queue names it: a need comes
  /// first, then a not-alongside partner, then its wait for a lane.
  String? get waiting {
    if (lane) return null;
    if (needs.isNotEmpty) return 'need';
    if (notAlongside.isNotEmpty) return 'not_alongside';
    return 'lane';
  }

  /// The items its wait names: its needs for a need, its partners for a
  /// not-alongside wait, none for a lane.
  List<String> get on {
    if (lane) return const [];
    if (needs.isNotEmpty) return needs;
    if (notAlongside.isNotEmpty) return notAlongside;
    return const [];
  }
}

/// The 45 orders, in queue rank order: wo-01..wo-25 are roots (no needs),
/// wo-26..wo-45 stand on them in three layers. The needs within the first
/// layer run against the queue's order, so the graph as queued crosses many
/// lines and the ordering has something to reduce.
List<QueueFixtureOrder> strixQueueFixture() => const [
  QueueFixtureOrder(
    'wo-01',
    'Prioritize intake queue labels',
    lane: true,
    state: 'implementing',
  ),
  QueueFixtureOrder('wo-02', 'Telemetry host reachability chips'),
  QueueFixtureOrder('wo-03', 'Reclaim abandoned checkouts after a crash'),
  QueueFixtureOrder('wo-04', 'Factory floor DAG & conduits'),
  QueueFixtureOrder('wo-05', 'Journal size 3 compaction'),
  QueueFixtureOrder('wo-06', 'Native apps 1'),
  QueueFixtureOrder('wo-07', 'Ship gate panel'),
  QueueFixtureOrder('wo-08', 'Reviewer retry budget'),
  QueueFixtureOrder('wo-09', 'Worker rack collapse'),
  QueueFixtureOrder('wo-10', 'Lane lease renewal'),
  QueueFixtureOrder('wo-11', 'Provider pause words'),
  QueueFixtureOrder('wo-12', 'Checks timeout wording'),
  QueueFixtureOrder('wo-13', 'Plan progress meter'),
  QueueFixtureOrder('wo-14', 'Backlog priority column'),
  QueueFixtureOrder(
    'wo-15',
    'Merge conflict recovery',
    lane: true,
    state: 'reviewing',
  ),
  QueueFixtureOrder('wo-16', 'Idle reviewer nudge'),
  QueueFixtureOrder('wo-17', 'Pull request restack'),
  QueueFixtureOrder('wo-18', 'Forge draft sync'),
  QueueFixtureOrder('wo-19', 'Draft resume after stop'),
  QueueFixtureOrder('wo-20', 'Run history pruning'),
  QueueFixtureOrder('wo-21', 'Session transcript search'),
  QueueFixtureOrder('wo-22', 'Attach handshake retry'),
  QueueFixtureOrder('wo-23', 'Daemon status JSON'),
  QueueFixtureOrder('wo-24', 'Preview URL template'),
  QueueFixtureOrder('wo-25', 'Fleet hosts file'),
  QueueFixtureOrder(
    'wo-26',
    'Queue row drag grip',
    needs: ['wo-14'],
    notAlongside: ['wo-37'],
  ),
  QueueFixtureOrder('wo-27', 'Priority pill contrast', needs: ['wo-13']),
  QueueFixtureOrder(
    'wo-28',
    'Up next claim order',
    needs: ['wo-12'],
    notAlongside: ['wo-14'],
  ),
  QueueFixtureOrder('wo-29', 'Blocked reason words', needs: ['wo-11']),
  QueueFixtureOrder('wo-30', 'Order graph folding', needs: ['wo-10', 'wo-09']),
  QueueFixtureOrder('wo-31', 'DAG node status words', needs: ['wo-08']),
  QueueFixtureOrder('wo-32', 'Edge track spacing', needs: ['wo-07']),
  QueueFixtureOrder('wo-33', 'Column crossing count', needs: ['wo-06']),
  QueueFixtureOrder('wo-34', 'Chain highlight fade', needs: ['wo-05', 'wo-04']),
  QueueFixtureOrder('wo-35', 'Phone graph chain', needs: ['wo-03']),
  QueueFixtureOrder('wo-36', 'Graph pan indicator', needs: ['wo-02']),
  QueueFixtureOrder(
    'wo-37',
    'Isolated item chips',
    needs: ['wo-01', 'wo-14'],
  ),
  QueueFixtureOrder('wo-38', 'Order card open control', needs: ['wo-37']),
  QueueFixtureOrder(
    'wo-39',
    'Lane slot step words',
    needs: ['wo-36', 'wo-01'],
  ),
  QueueFixtureOrder(
    'wo-40',
    'Held since tip',
    needs: ['wo-35', 'wo-09'],
    notAlongside: ['wo-42'],
  ),
  QueueFixtureOrder('wo-41', 'Stale queue banner', needs: ['wo-33']),
  QueueFixtureOrder('wo-42', 'Move failure wording', needs: ['wo-30', 'wo-12']),
  QueueFixtureOrder('wo-43', 'Tier header grouping', needs: ['wo-40']),
  QueueFixtureOrder(
    'wo-44',
    'Move to top command',
    needs: ['wo-39', 'wo-35'],
  ),
  QueueFixtureOrder('wo-45', 'Backlog priority picker', needs: ['wo-38']),
];

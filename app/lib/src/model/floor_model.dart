import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/factory_summary.dart' show FactorySignalInfo;
import 'age.dart';
import 'dag_model.dart';
import 'factory_hold.dart';
import 'factory_priority.dart';
import 'hosts_model.dart' show HostDrain, HostDrainControl;
import 'local_time.dart';
import 'merge_phase.dart';
import 'nav_model.dart' show projectName;
import 'overview_model.dart' show HostCapacity, SpendSummary;
import 'model_choices.dart' show RouteRole, RouteSpec;
import 'plan_progress.dart' show PlanTaskProgress;
import 'provider_words.dart';
import 'queue_graph_layout.dart';
import 'queue_model.dart' show QueueRow;
import 'rack_model.dart';
import 'revision_model.dart' show PlanChangeWaiting, planChangeWaitingOn;
import 'thread_ref.dart';
import 'work_item_model.dart';

/// One work order card projected for the Factory Floor assembly line.
@immutable
class FloorOrderSummary {
  const FloorOrderSummary({
    required this.host,
    required this.item,
    this.merge,
    required this.code,
    required this.projectName,
    required this.stage,
    required this.status,
    required this.doneSteps,
    required this.totalSteps,
    required this.progressLabel,
    required this.summaryLabel,
    required this.summaryStatus,
    required this.dag,
    this.held = false,
    this.hold,
    this.pauseWords,
    this.handover = false,
    this.workerAsk,
    this.planChange,
    this.priority = const PriorityInfo.normal(),
    this.placedHost = '',
    this.unreachableSince,
    this.hostLoss,
    this.signals = const [],
  });

  /// The item's early warnings from the bridge's summary: kind, text and
  /// whether it is a warning rather than info.
  final List<FactorySignalInfo> signals;

  final String host;
  final FactoryItem item;

  /// What the store knows of the item's merge beyond the item itself
  /// (`merge_phase.dart`), or null.
  final MergePhase? merge;

  final String code;
  final String projectName;
  final Stage stage;
  final ThreadStatus status;
  final int doneSteps;
  final int totalSteps;
  final String progressLabel;
  final String summaryLabel;

  /// The item's priority as the bridge derived it (factory queue priority D2):
  /// its own tier, the effective tier, and the donor that raised it when one
  /// did. A bridge that served no status leaves the item's own tier alone.
  final PriorityInfo priority;

  /// The status the summary is tinted with: the order's own, except that an
  /// order waiting on checks one of which has failed reads as failed.
  final ThreadStatus summaryStatus;
  final FloorDag dag;

  /// Whether a hold keeps the order's next step from starting: it is waiting,
  /// and nothing is running for it.
  final bool held;

  /// Whether the daemon update holding it is a hand-over, so its worker goes on
  /// running in the next daemon rather than finishing first (fast restart, R3).
  final bool handover;

  /// What holds it, when something does: a daemon update, or a model provider's
  /// plan window with the provider and the time it resets (subscription usage
  /// plan 4 decision 7).
  final FactoryHold? hold;

  /// Who paused the host and why, when this item's next step is held by that
  /// pause. It replaces the card's activity line; an item with a decision of
  /// its own is not reported held, so its question stays on the card.
  final String? pauseWords;

  /// The request the order's worker agent is parked on when the queue says the
  /// order waits on a person and the order holds no decision: a tool approval
  /// or a question, as the bridge's queue reported it. Null otherwise — the
  /// Floor never guesses a worker's ask from anything but that answer.
  final FactoryWorkerAsk? workerAsk;

  /// The plan change waiting for the person's authorization, or null when none
  /// is. One the person authorized applies at the item's next step and is not
  /// their move any more, so it is not held here.
  final PlanChangeWaiting? planChange;

  /// The host the item's work runs on, as the home placed it (multi-host
  /// factory design H5, decision 3), or empty when it is placed on no host
  /// yet.
  final String placedHost;

  /// When the home last knew the item's placed host unreachable (multi-host
  /// factory design H7, decision 1), or null when it is reachable or the home
  /// has not said.
  final DateTime? unreachableSince;

  /// The record of the host this item's work was lost with, from its journal's
  /// latest `host_lost` event (multi-host factory design H7, decision 3), or
  /// null when no host was recorded lost for it.
  final FactoryHostLoss? hostLoss;

  /// The host the order's row and modal name: the host its work runs on when
  /// the home placed it on one, else the daemon this Studio read it from.
  String get workHost => placedHost.isEmpty ? host : placedHost;
}

/// One item a host listed that this Studio could not decode (self-resolving
/// stops 8): a row in *Needs you*, not a lost floor.
@immutable
class FloorUnreadableRow {
  const FloorUnreadableRow({
    required this.host,
    required this.id,
    this.title = '',
    required this.error,
  });

  final String host;

  /// The id the raw JSON carried, or "" when it carried none.
  final String id;

  /// The title the raw JSON carried, or "" when it carried none.
  final String title;

  /// Why the item could not be decoded: what Copy details copies.
  final String error;
}

/// One lane of the host's queue as the rack draws it (queue spec §8): the
/// order holding it, or nothing.
@immutable
class FloorLaneSlot {
  const FloorLaneSlot({
    required this.number,
    required this.host,
    this.itemID,
    this.title,
    this.status = ThreadStatus.idle,
    this.step = '',
    this.heldFor = '',
    this.heldSince,
  });

  /// The lane's 1-based number, as the host counts them.
  final int number;

  /// The host whose queue runs these lanes, or empty before one is known.
  final String host;

  /// The order holding the lane, or null when the lane is empty.
  final String? itemID;

  /// That order's title.
  final String? title;

  /// Running while an order holds the lane; idle while it is empty.
  final ThreadStatus status;

  /// The holder's step in words ("implementing", "reviewing", "repairing"),
  /// or empty when the lane is free or the step is unknown.
  final String step;

  /// How long the holder has held the lane, relative ("20m"), or empty when
  /// the lane is free or the bridge gave no time.
  final String heldFor;

  /// When the holder took the lane, when the bridge said, for an exact-time tip.
  final DateTime? heldSince;

  /// Whether an order holds this lane.
  bool get filled => itemID != null;
}

/// One host's lanes on the Floor's rack (multi-host factory design H9,
/// decision 1): the host's name, whether the home can reach it, what its last
/// capacity report said it can run, and its lanes in the host's own numbering.
@immutable
class FloorHostRack {
  const FloorHostRack({
    required this.host,
    required this.lanes,
    required this.held,
    this.unreachableSince,
    this.capacity,
  });

  /// The host's name, as the home names it in an item's placement.
  final String host;

  /// One slot per lane the host runs, in the host's own 1-based numbering.
  final List<FloorLaneSlot> lanes;

  /// How many of its lanes an order holds now.
  final int held;

  /// When the home last knew this host unreachable, or null when it is
  /// reachable or the home has not said.
  final DateTime? unreachableSince;

  /// The host's last capacity report, or null when the host never answered.
  final FactoryHostCapacity? capacity;

  /// Whether the home cannot reach the host now.
  bool get unreachable => unreachableSince != null;

  /// How many of the host's lanes are free now.
  int get free => lanes.where((lane) => !lane.filled).length;

  /// Whether the home reports how many lanes it runs here: a host whose lanes
  /// it has not set runs none, and the rack says so rather than drawing an
  /// empty host as a host with nothing to run.
  bool get hasLanes => lanes.isNotEmpty;

  /// What the host's last report says it can run, in words: its free agent
  /// slots, the disk above its floor and the memory it has. Each part the
  /// host could not measure is left out, and a host that never answered says
  /// it reported no capacity.
  String get capacityWords => hostCapacityWords(capacity);
}

/// The words one host's capacity report is shown in: its free agent slots,
/// the free disk above its floor and the memory available. Each part the host
/// could not measure is left out rather than read as zero, and a host that
/// never answered says so.
String hostCapacityWords(FactoryHostCapacity? cap) {
  if (cap == null) return 'no capacity reported';
  final parts = <String>[
    cap.freeSlots == 1 ? '1 free slot' : '${cap.freeSlots} free slots',
    // The wire omits `diskKnown` and `freeDisk` together on a host that
    // cannot measure its room, so neither being absent is read as zero space
    // above the floor.
    if (cap.diskKnown == true && cap.freeDisk != null)
      cap.freeDisk! < 0
          ? 'below its disk floor'
          : '${hostBytesWords(cap.freeDisk!)} above its disk floor',
    if (cap.memoryAvailable != null)
      '${hostBytesWords(cap.memoryAvailable!)} memory',
  ];
  return parts.join(' · ');
}

/// A byte count in the largest unit that keeps it whole: GiB, MiB or KiB, and
/// bytes below a kibibyte.
String hostBytesWords(int bytes) {
  final size = bytes.abs();
  final sign = bytes < 0 ? '-' : '';
  if (size >= 1024 * 1024 * 1024) {
    return '$sign${(size / (1024 * 1024 * 1024)).toStringAsFixed(1)} GiB';
  }
  if (size >= 1024 * 1024) {
    return '$sign${(size / (1024 * 1024)).ceil()} MiB';
  }
  if (size >= 1024) return '$sign${(size / 1024).ceil()} KiB';
  return '$sign$size B';
}

/// Whether an item can be moved to another host (multi-host factory design
/// H5, decision 5): it is placed on a host, its latest round is published and
/// no worker is running — a parked worker stopped its runtime — and no step is
/// in flight.
bool factoryItemCanMove(FactoryItem item) {
  if ((item.placement?.name ?? '').trim().isEmpty) return false;
  if (item.rounds.isEmpty) return false;
  if (item.rounds.last.headSHA.trim().isEmpty) return false;
  for (final effect in item.effects) {
    if (effect.status == 'prepared' ||
        effect.status == 'dispatched' ||
        effect.status == 'uncertain') {
      return false;
    }
  }
  for (final worker in item.workers) {
    if (!worker.parked) return false;
  }
  return true;
}

/// How long a host's capacity report stays fresh (multi-host factory design
/// H5, decision 1): the bridge's own cadence, after which the report is
/// unknown capacity and the host admits nothing new.
const factoryCapacityTTL = Duration(seconds: 30);

/// The least memory a host must leave available to run lanes when the home
/// names no floor (multi-host factory design H5, decision 2): one gibibyte.
const factoryDefaultMemoryFloor = 1 << 30;

/// The hosts an item may move to (multi-host factory design H5, decision 5,
/// H9): the hosts the home last reported capacity for that admit the item —
/// its project named there, its approved workspace available, a report the home
/// has read within its cadence, and room above its disk and memory floors —
/// other than the host it is placed on and any host the home cannot reach.
///
/// It mirrors the bridge's own admission (`factoryHostLacks`), so a target the
/// home would refuse is not offered. A target that lacks only a free lane is
/// offered and busy: the bridge places the item there to wait for a lane. A
/// host that never answered is left out rather than offered, and the home's
/// grant for a peer host is its report's projects, which the project check
/// already reads: the Studio is not shown the home's grants per host.
List<String> factoryMoveTargets({
  required FactoryItem item,
  required List<FactoryHostCapacity> hostCapacities,
  Map<String, DateTime> hostUnreachable = const {},
  DateTime? now,
  int memoryFloor = 0,
}) {
  final current = (item.placement?.name ?? '').trim();
  final config = item.approvals.isNotEmpty
      ? item.approvals.last.config
      : item.draft.config;
  final floor = memoryFloor <= 0 ? factoryDefaultMemoryFloor : memoryFloor;
  final out = <String>[];
  for (final cap in hostCapacities) {
    final host = (cap.host ?? '').trim();
    if (host.isEmpty || host == current) continue;
    if (out.contains(host)) continue;
    // A host the home cannot reach admits nothing new (design H7).
    if (hostUnreachable.containsKey(host)) continue;
    // A report the home has not read within its cadence is unknown
    // capacity, so the host admits nothing new (design H5).
    if (now != null) {
      final seen = DateTime.tryParse(cap.observedAt);
      if (seen == null ||
          now.toUtc().difference(seen.toUtc()) > factoryCapacityTTL) {
        continue;
      }
    }
    final projects = cap.projects ?? const <String>[];
    if (item.projectRoot.isNotEmpty) {
      if (!projects.contains(item.projectRoot)) continue;
    } else if (projects.isEmpty) {
      continue;
    }
    if (!config.native && config.workspace.isNotEmpty) {
      final workspaces = cap.workspaces ?? const <String>[];
      if (!workspaces.contains(config.workspace)) continue;
    }
    // Below its disk or memory floor a host runs no lane, so the bridge
    // refuses a move there (design H6).
    if (cap.diskKnown == true && cap.freeDisk != null && cap.freeDisk! < 0) {
      continue;
    }
    if (cap.memoryAvailable != null && cap.memoryAvailable! < floor) {
      continue;
    }
    out.add(host);
  }
  return out;
}

/// One row of the queue page's Up next section: a place in the bridge's claim
/// order, the step it would run there, and whether it starts on the next pass.
@immutable
class FloorQueueNextRow {
  const FloorQueueNextRow({
    required this.rank,
    required this.itemID,
    required this.code,
    required this.title,
    required this.step,
    required this.priority,
    required this.nextPass,
  });

  /// Its 1-based place in the claim order.
  final int rank;

  final String itemID;

  /// The order's short code, as a card shows it.
  final String code;

  final String title;

  /// The step it would run, in words ("starts fresh", "resumes for review").
  final String step;

  /// The effective tier the scheduler uses, never re-derived here.
  final PriorityInfo priority;

  /// Whether it would take a lane on the next pass: one of the first *free
  /// lanes* rows. The rest start when a lane frees.
  final bool nextPass;
}

/// One item a blocked order waits on, for its link to that order.
@immutable
class FloorQueueWaitOn {
  const FloorQueueWaitOn({required this.itemID, required this.title});

  final String itemID;
  final String title;
}

/// One row of the queue page's Blocked section: an owned item waiting on
/// something other than a lane or a person, worded as what unblocks it.
@immutable
class FloorQueueBlocked {
  const FloorQueueBlocked({
    required this.itemID,
    required this.code,
    required this.title,
    required this.reason,
    required this.status,
    this.waitsOn = const [],
    this.priority = const PriorityInfo.normal(),
  });

  final String itemID;

  /// The order's short code, as a card shows it.
  final String code;

  final String title;

  /// What unblocks it, in words: "Starts when Native apps 1 is ready",
  /// "Not alongside X, which holds a lane", "Waits for disk".
  final String reason;

  final ThreadStatus status;

  /// The items it waits on, by id and title, for links; empty for a wait that
  /// names no item (disk, provider, slot, CI).
  final List<FloorQueueWaitOn> waitsOn;

  /// The item's priority as the bridge derived it, never re-derived here.
  final PriorityInfo priority;
}

/// One waiting order in the Floor's queue view: where it ranks, and why it
/// waits in words — "Waiting for a lane", "Waiting for *title*", "Not
/// alongside *title*", "Waiting for CI", "Waiting for you".
///
/// The words live here rather than in `QueueModel` (which keeps the
/// scheduler's own reason) because they are the screen's reading of it.
@immutable
class FloorQueueRow {
  const FloorQueueRow({
    required this.itemID,
    required this.code,
    required this.title,
    required this.rank,
    required this.reason,
    required this.status,
    this.priority = const PriorityInfo.normal(),
    this.showTierGroup = false,
  });

  final String itemID;

  /// The order's short code, as a card shows it.
  final String code;

  final String title;

  /// Its 1-based place in the waiting list, which is what the ranked list
  /// shows.
  final int rank;

  /// Why it waits, in words.
  final String reason;

  final ThreadStatus status;

  /// The item's priority as the bridge derived it (factory queue priority D2),
  /// never re-derived in Dart.
  final PriorityInfo priority;

  /// Whether the waiting list draws tier headers: true when any waiting row
  /// is above `normal`, so an unprioritized queue is calm and unchanged.
  final bool showTierGroup;
}

/// One node of the queue's order graph: an order queued or running now.
@immutable
class FloorQueueNode {
  const FloorQueueNode({
    required this.itemID,
    required this.code,
    required this.title,
    required this.status,
    required this.layer,
    required this.index,
    required this.workerLabel,
    required this.metricLabel,
    this.statusWord = '',
    this.chain = const {},
  });

  final String itemID;
  final String code;
  final String title;
  final ThreadStatus status;

  /// The column it sits in and its row there, ordered to cross fewer lines
  /// (factory queue page D3).
  final int layer;
  final int index;
  final String workerLabel;
  final String metricLabel;

  /// Its status in the queue's words: "Running", "Waiting for a lane",
  /// "Waiting for you", "Blocked", "Ready" or "Needs you" (factory queue
  /// page D3).
  final String statusWord;

  /// The ids of its chain: itself, its transitive needs and its transitive
  /// dependents (factory queue page D3).
  final Set<String> chain;
}

/// One edge between two orders (queue spec §5.1): a need, or two orders that
/// may not run alongside each other.
@immutable
class FloorQueueEdge {
  const FloorQueueEdge({
    required this.from,
    required this.to,
    required this.notAlongside,
    this.tracks = const [],
  });

  final String from;
  final String to;
  final bool notAlongside;

  /// The track the edge takes in each gap it crosses, from the gap after
  /// [from]'s column (factory queue page D3).
  final List<int> tracks;
}

/// One order with no edge in the queue's order graph: drawn as a chip above
/// the graph rather than as a node (factory queue page D3).
@immutable
class FloorQueueIsolated {
  const FloorQueueIsolated({
    required this.itemID,
    required this.code,
    required this.title,
    required this.status,
  });

  final String itemID;
  final String code;
  final String title;
  final ThreadStatus status;
}

/// How serious a [HealthRow] is (health cards H3), worst first.
enum HealthTone {
  /// Work has stopped.
  stopped,

  /// Work is slower, or something is failing.
  warning,

  /// Something on its way that needs nobody: a restart.
  note,
}

/// A work item a health row links to, on the host that reported it.
typedef HealthItem = ({String host, String id, String title});

/// One of the factory's own troubles, as a card says it (health cards H3).
@immutable
class HealthRow {
  const HealthRow(
    this.title,
    this.detail, {
    this.tone = HealthTone.warning,
    this.command,
    this.age,
    this.host,
    this.pause,
    this.items = const [],
  });

  /// What happened, in a few words and with no full stop.
  final String title;

  /// What it means, in one or two sentences, or empty when [title] says it all.
  final String detail;

  final HealthTone tone;

  /// The command that puts it right, run on the host, or null.
  final String? command;

  /// How long ago it began ("4m"), or null when that is not known.
  final String? age;

  /// The host whose update page the card opens, or null.
  final String? host;

  /// The pause the card offers, or null.
  final HealthPause? pause;

  /// The work items the row is about, each opened from the card, or empty.
  final List<HealthItem> items;

  /// This row with [name] in its title, for a Floor that shows several hosts.
  HealthRow onHost(String name) => HealthRow(
    '$title on $name',
    detail,
    tone: tone,
    command: command,
    age: age,
    host: host,
    pause: pause,
    items: items,
  );
}

/// What the restart row offers: asking the host's drain to pause the running
/// Factory worker turns at a safe point rather than wait for them (fast
/// restart, R5/R8).
///
/// It is shown only while the drain is full, waits on worker turns, has not
/// already asked for a yield, and the host reports a drain control this Studio
/// may use. [permitted] says whether the host lets this Studio ask: a host
/// that only reports its update is shown the command to run instead.
@immutable
class HealthPause {
  const HealthPause({
    required this.host,
    required this.drainId,
    required this.turns,
    required this.permitted,
  });

  /// The host whose drain would pause.
  final String host;

  /// The operation the yield is recorded on: the route names the drain, never
  /// "whatever is in flight".
  final String drainId;

  /// How many Factory worker turns the drain is waiting on, which the sheet
  /// names.
  final int turns;

  /// Whether the host lets this Studio ask. False means the sheet shows the
  /// command to run on the host instead.
  final bool permitted;
}

/// How long one scheduling pass may run before the Floor calls the scheduler
/// stuck. It matches the bridge's own `factoryPassStuckAfter`
/// (`web/bridge/factory_health.go`): a pass is the assessment and the tick over
/// a host's items, a handful of forge reads each, and the bridge's poll delay is
/// fifteen seconds by default, so five minutes is twenty of those — far past a
/// pass that is making progress, and well inside the twenty minutes the pass of
/// 14 December sat blocked (reliability finding 2).
const factoryPassStuckAfter = Duration(minutes: 5);

/// The factory's own troubles as rows, in the order the Floor draws them
/// (legibility spec D8): nothing at all on a healthy factory, and nothing at
/// all when the bridge does not say.
///
/// A null [health] is a bridge that does not serve the route — an older daemon —
/// and it adds no row exactly as a healthy factory does: an absent answer is
/// never drawn as health, and never as trouble either. A "waiting" scheduler
/// adds no row for the same reason: start-up recovery is short and is already
/// shown elsewhere.
///
/// [now] is the clock the rows are aged against, so a caller that pins it pins
/// the relative ages with it.
///
/// [workerAgents] names the agents the Factory runs workers on when the caller
/// knows them, so the restart row offers only the turns a yield stops: an agent
/// no item holds is a fleet agent's, which a drain hands over rather than
/// pauses (fast restart, R5). Absent it, no blocker is a worker's turn.
List<HealthRow> factoryHealthRows(
  String host,
  FactoryHealth? health,
  DateTime now, {
  HostDrain? drain,
  Set<String> workerAgents = const {},
}) {
  if (health == null && drain == null) return const [];
  final rows = <HealthRow>[];

  // A restart on its way (fast restart, R8): the row says what the drain is
  // moving to, how it ends, what it waits on and for how long, and offers the
  // one thing the Floor may ask it — pausing the worker turns it waits on. It
  // stands in for the rows about a daemon restart, because it says the same in
  // the operator's terms and adds what the others cannot.
  final restartRow = _restartRow(host, drain, now, workerAgents);
  // A bridge that serves no health route says nothing about the scheduler, and
  // a restart under way is all there is to draw.
  if (health == null) {
    return restartRow == null ? const [] : List.unmodifiable([restartRow]);
  }
  if (restartRow == null && health.scheduler == 'stopped') {
    rows.add(
      HealthRow(
        'The factory has stopped',
        'Nothing moves until Marshal restarts. Run this on $host:',
        tone: HealthTone.stopped,
        command: 'marshal daemon restart',
      ),
    );
  }
  if (restartRow == null && health.scheduler == 'stuck') {
    final lastError = (health.lastError ?? '').trim();
    rows.add(
      HealthRow(
        'The factory is stuck',
        lastError.isEmpty
            ? 'Nothing moves until Marshal restarts. Run this on $host:'
            : 'Nothing moves until Marshal restarts. The error: $lastError. '
                  'Run this on $host:',
        tone: HealthTone.stopped,
        command: 'marshal daemon restart',
      ),
    );
  }

  // A pass that has not returned, far past the time a pass takes (reliability
  // finding 2): the scheduler is inside one pass, so it is not starting the
  // next one, and the person is told that rather than left with a last good
  // pass that simply stops moving. The bridge reports the start; the threshold
  // is the same one the bridge warns at, so the log and the screen agree. A
  // stuck scheduler says the same thing and adds no second row.
  final passStartedAt = DateTime.tryParse(health.passStartedAt ?? '');
  if (health.scheduler != 'stuck' &&
      passStartedAt != null &&
      now.difference(passStartedAt) >= factoryPassStuckAfter) {
    rows.add(
      HealthRow(
        'No new work is starting',
        'The factory has been on one step since '
            '${exactTimeLabel(passStartedAt)}.',
        tone: HealthTone.warning,
        age: relativeAge(passStartedAt, now),
      ),
    );
  }

  if (health.failures > 0) {
    final at = DateTime.tryParse(health.lastErrorAt);
    // The bridge's own sentence about the failed pass, not an exception this
    // client caught: it is the daemon's report of what went wrong, so it is
    // shown as the bridge worded it rather than run through describeFailure.
    final reported = (health.lastError ?? '').trim();
    rows.add(
      HealthRow(
        health.failures == 1
            ? 'The factory hit an error'
            : 'The factory hit an error ${health.failures} times in a row',
        reported.isEmpty
            ? 'It keeps trying.'
            : 'It keeps trying. The error: $reported',
        tone: HealthTone.warning,
        age: at == null ? null : relativeAge(at, now),
      ),
    );
  }

  if (health.failingItems > 0) {
    final n = health.failingItems;
    rows.add(
      HealthRow(
        "Checks can't be read for $n ${n == 1 ? 'item' : 'items'}",
        'Their checks and merges wait. The factory keeps trying, and agents '
            'keep working.',
        tone: HealthTone.warning,
      ),
    );
  }

  // A daemon that reports no kind draws today's row (fast restart, R8). While
  // a drain is under way its own row says the same and more, so the legacy row
  // is not drawn beside it.
  final restart = health.restart;
  if (restartRow != null) {
    rows.add(restartRow);
  } else if (restart != null) {
    final refused = (restart.refused ?? '').trim();
    if (refused.isNotEmpty) {
      rows.add(
        HealthRow(
          'The new build failed to start',
          refused,
          tone: HealthTone.warning,
        ),
      );
    } else {
      final waitingFor = (restart.waitingFor ?? '').trim();
      rows.add(
        HealthRow(
          'A new build is ready',
          'It loads when nothing is running'
              '${waitingFor.isEmpty ? '' : ' (waiting for: $waitingFor)'}. '
              'To load it now, run this on $host:',
          tone: HealthTone.note,
          command: 'marshal daemon restart',
        ),
      );
    }
  }

  // A repository whose saved token the forge refused with a 401: its items
  // wait where they are until a token is accepted.
  for (final refusal in health.tokenRefusals ?? const <FactoryTokenRefusal>[]) {
    rows.add(
      HealthRow(
        '${refusal.forge} refuses the saved token',
        'Work on ${refusal.repoID} waits. Save a new token in '
            'Settings › Connections, and it goes on by itself.',
        tone: HealthTone.warning,
      ),
    );
  }

  // The host's early warnings are cards too (health cards H6), after the
  // factory's own rows. An older daemon sends the old words, which are drawn
  // as the title unchanged.
  for (final signal in health.signals ?? const <FactorySignal>[]) {
    final items = signal.kind == 'review_escape'
        ? [
            for (final item in signal.items ?? const <FactorySignalItem>[])
              (host: host, id: item.id, title: item.title),
          ]
        : const <HealthItem>[];
    final detail = switch (signal.kind) {
      'tmp_space' => 'Builds may start to fail.',
      'model_failures' => 'The factory tries them again, so work is slower.',
      'review_escape' =>
        items.isEmpty
            ? 'Its reviews may be missing problems.'
            : 'Its reviews may be missing problems. The work it passed:',
      _ => '',
    };
    rows.add(
      HealthRow(
        signal.text,
        detail,
        tone: signal.severity == 'warn' ? HealthTone.warning : HealthTone.note,
        items: items,
      ),
    );
  }

  final indexed = rows.indexed.toList()
    ..sort((a, b) {
      final byTone = a.$2.tone.index.compareTo(b.$2.tone.index);
      if (byTone != 0) return byTone;
      return a.$1.compareTo(b.$1);
    });
  return List.unmodifiable([for (final row in indexed) row.$2]);
}

/// The waits that end by themselves, as the status line says them (health cards
/// H2): the forge's pause, then each provider whose turns wait until a known
/// time. A provider that is paused is left out, because the line above the list
/// names it. Empty when [health] is null or every time has passed.
List<String> factoryWaits(FactoryHealth? health, DateTime now) {
  if (health == null) return const [];
  final waits = <String>[];
  final pausedAt = DateTime.tryParse(health.forgePausedTil);
  if (pausedAt != null && pausedAt.isAfter(now)) {
    waits.add('Checks resume at ${localClockLabel(pausedAt, now)}');
  }
  final pausedProviders = <String>{};
  for (final pause in health.providerPauses ?? const <FactoryProviderPause>[]) {
    final until = DateTime.tryParse(pause.until);
    if (until == null || !until.isAfter(now)) continue;
    pausedProviders.add(pause.provider);
  }
  for (final pool
      in health.providerPools ?? const <FactoryProviderPoolStatus>[]) {
    if (pausedProviders.contains(pool.provider)) continue;
    final retry = DateTime.tryParse(pool.retryAt ?? '');
    if (retry == null || !retry.isAfter(now)) continue;
    waits.add(
      '${providerDisplayName(pool.provider)} takes more work at '
      '${localClockLabel(retry, now)}',
    );
  }
  return List.unmodifiable(waits);
}

/// The prefix the bridge names an agent's own owner with
/// (`drainOwnerAgentPrefix`, `web/bridge/fleet.go`): the owner a Factory
/// worker's turn holds while it runs.
const _agentOwnerPrefix = 'agent:';

/// The Factory worker turns [drain] is waiting on: the blockers that are a
/// worker's own agent, as [workerAgents] names the Factory's workers (fast
/// restart, R5). Every other blocker — a fleet agent, a project child, a
/// bridge reservation — is not work a yield stops, so the offer counts and
/// names only these.
int _workerTurns(HostDrain drain, Set<String> workerAgents) {
  var turns = 0;
  for (final blocker in drain.blockers) {
    final owner = blocker.owner;
    if (!owner.startsWith(_agentOwnerPrefix)) continue;
    final id = owner.substring(_agentOwnerPrefix.length);
    if (!workerAgents.contains(id)) continue;
    turns += blocker.running;
  }
  return turns;
}

/// The Floor's restart row while [host]'s drain is installing, draining or
/// activating (fast restart, R8): one "Daemon" row that says what build it is
/// moving to, how the restart ends, what it waits on and for how long, and
/// offers *Pause running work now* when the drain is a full one held by
/// Factory worker turns on a host that lets this Studio ask.
///
/// It is null when nothing is under way, and on a daemon that reports no
/// [DrainStatus.kind] — an older daemon keeps today's row and offers no
/// button. A drain whose phase is not one of the three is settled, and the
/// rows about a settled outcome are today's.
HealthRow? _restartRow(
  String host,
  HostDrain? drain,
  DateTime now,
  Set<String> workerAgents,
) {
  final status = drain?.status;
  if (drain == null || status == null) return null;
  final kind = (status.kind ?? '').trim();
  if (kind.isEmpty) return null;
  final underWay = switch (status.phase) {
    DrainPhase.drainPhaseInstalling ||
    DrainPhase.drainPhaseDraining ||
    DrainPhase.drainPhaseActivating => true,
    _ => false,
  };
  if (!underWay) return null;

  final version = (status.target?.version ?? status.staged?.version ?? '')
      .trim();
  final to = version.isEmpty ? 'a new build' : version;
  final handover = kind == _drainKindHandover;
  final turns = drain.runningTurns;
  // The turns this Studio may pause are the Factory workers' own: a drain held
  // by another owner's agents is said in the same sentence and offered
  // nothing, because a yield stops no fleet agent (fast restart, R5).
  final pauseTurns = _workerTurns(drain, workerAgents);
  final reason = (status.fullReason ?? '').trim();

  final String what;
  if (drain.pausing && (pauseTurns > 0 || workerAgents.isEmpty)) {
    // A yield stops only the Factory's worker turns, so the count names those
    // when the caller knows its workers: a fleet agent's turn is not said to
    // be pausing. A caller that knows no worker is shown every running turn
    // rather than a zero.
    final n = workerAgents.isEmpty ? turns : pauseTurns;
    what = 'pausing $n turn${n == 1 ? '' : 's'}';
  } else if (handover) {
    what = 'agents keep running';
  } else if (turns > 0) {
    what = 'waiting for $turns running turn${turns == 1 ? '' : 's'}';
  } else if (drain.blockers.isNotEmpty) {
    final name = (drain.blockers.first.name ?? '').trim();
    what = 'waiting for ${name.isEmpty ? drain.blockers.first.owner : name}';
  } else {
    what = 'waiting for the bridge\'s own work';
  }

  // The full reason is the daemon's own words for why this one could not hand
  // over, and it is shown on the row so the person does not have to open the
  // host to learn why agents are not simply keeping on.
  final explanation = !handover && reason.isNotEmpty ? ' ($reason)' : '';
  final upperWhat = what.isEmpty
      ? what
      : what[0].toUpperCase() + what.substring(1);
  final detail = '$upperWhat$explanation.';

  final requestedAt = status.requestedAt;
  final age = requestedAt == null || requestedAt <= 0
      ? null
      : relativeAge(
          DateTime.fromMillisecondsSinceEpoch(requestedAt, isUtc: true),
          now,
        );

  // *Pause running work now* is offered only when every one of its conditions
  // holds: a full drain, not already yielding, Factory worker turns to pause,
  // and a host that lets this Studio ask.
  final pause = _restartPause(drain, handover: handover, turns: pauseTurns);

  return HealthRow(
    'Restarting to $to',
    detail,
    tone: HealthTone.note,
    age: age,
    host: host,
    pause: pause,
  );
}

/// The one action the restart row offers, or null when it offers none (fast
/// restart, R5/R8): *Pause running work now* is for a full drain that has not
/// asked for a yield yet, waits on Factory worker turns, and runs on a host
/// that enables Studio drain control.
HealthPause? _restartPause(
  HostDrain drain, {
  required bool handover,
  required int turns,
}) {
  if (handover) return null;
  final status = drain.status;
  if (status == null) return null;
  if (status.yield == true || drain.pausing) return null;
  if (turns <= 0) return null;
  final drainId = (status.operationID ?? '').trim();
  if (drainId.isEmpty) return null;
  // A host that advertises nothing gets nothing; one that only reports its
  // update is shown the command to run there instead (as the Daemon update
  // panel does today).
  if (drain.control == HostDrainControl.unavailable) return null;
  return HealthPause(
    host: drain.host,
    drainId: drainId,
    turns: turns,
    permitted: drain.control == HostDrainControl.permitted,
  );
}

/// The kind a drain that leaves the agents running reports (fast restart, R3).
const _drainKindHandover = 'handover';

/// How far back the Floor's Timeline view can look: its widest range (3 d,
/// floor-attention D8).
///
/// The attention list shows today's merges and nothing older (D1), so an item
/// merged on an earlier day is on the Timeline's axis while being absent from
/// the list. The model keeps one row per item inside this window for the
/// Timeline to draw, and the view narrows it to the range in force.
const floorMergedWindow = Duration(days: 3);

/// When [item] merged, or null when it has not: its delivery pull request
/// merged, or its receipt says so.
///
/// The instant is the latest completion record the item carries, falling back
/// to its last activity, so the Timeline's marker and the list's "merged
/// today" window are the same moment rather than two readings of it.
DateTime? mergedAtOf(FactoryItem item) {
  final receipt = completionReceiptOf(item);
  final merged = receipt != null
      ? receipt.merged
      : item.pRs.any((pr) => pr.state == 'merged');
  if (!merged) return null;
  DateTime? latest;
  for (final record in item.completion?.records ?? const []) {
    final at = DateTime.tryParse(record.at);
    if (at == null) continue;
    if (latest == null || at.isAfter(latest)) latest = at;
  }
  return latest ?? lastActiveOfItem(item);
}

/// Whether [item] merged on [now]'s own day: its delivery pull request merged,
/// or its receipt says so, and the merge falls on that day. "Today" is midnight
/// in the clock the screen is drawn against, so a test that pins the clock pins
/// the window with it.
bool isMergedToday(FactoryItem item, DateTime now) {
  final at = mergedAtOf(item);
  if (at == null) return false;
  final zone = now.isUtc ? at.toUtc() : at.toLocal();
  final midnight = now.isUtc
      ? DateTime.utc(now.year, now.month, now.day)
      : DateTime(now.year, now.month, now.day);
  return !zone.isBefore(midnight);
}

/// Complete immutable projection for the Factory Floor screen.
@immutable
class FloorModel {
  const FloorModel({
    required this.byStage,
    required this.allOrders,
    required this.timelineOrders,
    required this.selectedOrder,
    required this.selectedNode,
    required this.rack,
    required this.lanes,
    required this.held,
    required this.queueHost,
    required this.queue,
    required this.queueNodes,
    required this.queueEdges,
    this.queueNext,
    this.queueBlocked = const [],
    this.queueIsolated = const [],
    this.queueGaps = const [],
    this.hostRacks = const [],
    required this.hosts,
    required this.projects,
    required this.projectFilter,
    required this.needsYouCount,
    required this.readyPullCount,
    this.health = const [],
    this.spend,
    this.departed = const {},
    this.pausedOrders = const [],
    this.unreadable = const [],
    this.paused = false,
    this.pausedBy = '',
    this.pausedReason = '',
  });

  final Map<Stage, List<FloorOrderSummary>> byStage;
  final List<FloorOrderSummary> allOrders;

  /// The items a person paused (state `stopped`), which Work lists in a group
  /// of its own. They are not in [allOrders]: a paused item is not running,
  /// does not need the person and holds no lane, so it is in none of the
  /// counts, the rack, the graph or the queue that are drawn from [allOrders].
  final List<FloorOrderSummary> pausedOrders;

  /// The items this Studio could not decode, one row each, kept beside the
  /// readable orders rather than emptying the Floor.
  final List<FloorUnreadableRow> unreadable;

  /// The rows the Timeline view can draw (D8): every open item, and every item
  /// merged inside [floorMergedWindow] — which reaches further back than
  /// [allOrders], whose merges are today's only. The view narrows this to its
  /// range, so a 2 h axis shows no row it cannot cover.
  final List<FloorOrderSummary> timelineOrders;

  /// How many orders the assembly line's stations draw: [allOrders] without
  /// the ones waiting in the queue.
  int get lineCount =>
      byStage.values.fold(0, (count, orders) => count + orders.length);
  final FloorOrderSummary? selectedOrder;
  final FloorDagNode? selectedNode;
  final List<RackSlot> rack;

  /// The facts the worker rack's one line says when it is closed.
  RackSummary get rackSummary => summarizeRack(
    lanes: lanes.length,
    lanesBusy: lanes.where((lane) => lane.filled).length,
    slots: rack,
  );

  /// One slot per lane the host runs, filled or empty, in lane order.
  final List<FloorLaneSlot> lanes;

  /// The rack grouped by host, one group per host a multi-host factory runs
  /// lanes on: the host's name, its reachability, what its last capacity
  /// report said and its lanes in the host's own numbering (multi-host
  /// factory design H9, decision 1). It is empty for a single-host factory,
  /// whose rack is drawn exactly as it was, with no group heading.
  final List<FloorHostRack> hostRacks;

  /// How many lanes an order holds now.
  final int held;

  /// The host whose queue this is, or null before one has been read.
  final String? queueHost;

  /// Every waiting order, in rank order, with its reason in words.
  final List<FloorQueueRow> queue;

  /// The bridge's claim order as Up next, or null when the bridge served no
  /// claim order (an older daemon): Up next is left out rather than guessed.
  final List<FloorQueueNextRow>? queueNext;

  /// The owned orders blocked on something other than a lane or a person,
  /// worded as what unblocks them.
  final List<FloorQueueBlocked> queueBlocked;

  /// The queued and running orders, layered by what they need.
  final List<FloorQueueNode> queueNodes;

  /// The edges between those orders.
  final List<FloorQueueEdge> queueEdges;

  /// The queued orders with no edge in the graph: chips above it, never
  /// nodes (factory queue page D3).
  final List<FloorQueueIsolated> queueIsolated;

  /// The gap to the right of each column of the order graph, in logical
  /// pixels (factory queue page D3).
  final List<double> queueGaps;

  final List<HostCapacity> hosts;
  final List<String> projects;
  final String? projectFilter;
  final int needsYouCount;
  final int readyPullCount;

  /// The factory's own troubles, in the order they are drawn above the
  /// assembly line (legibility spec D8). It is empty on a healthy factory and
  /// when no bridge answered health, which is why the block is drawn only when
  /// there is a row: nothing to report draws nothing.
  final List<HealthRow> health;

  final SpendSummary? spend;

  /// The orders that left the floor because they ended, by host and id: the
  /// closed and the stopped. The floor draws none of them, so a sheet that was
  /// open on one when it ended reads how it ended here instead of showing the
  /// work it had.
  final Map<(String, String), FactoryItem> departed;

  /// The route each role is on for the order the floor has selected, or for the
  /// first one in flight when nothing is selected: what a bulk model change
  /// starts from (factory-model-routes).
  ///
  /// It is one order's routes, not the floor's, because routes are the item's
  /// own: a floor whose items were approved at different times holds several,
  /// and a sheet that invented a single answer would pre-fill a route no item
  /// runs on. A role no approval names is empty, which the sheet reads as
  /// "inherits one".
  Map<RouteRole, RouteSpec> get routesInForce =>
      routesOf((selectedOrder ?? allOrders.firstOrNull)?.item);

  /// How many work items a bulk model change reaches: every order on the floor
  /// that has not ended, which is what [allOrders] holds.
  int get changeableItems => allOrders.length;

  /// Whether a person has halted this host's factory (factory-pause): no new
  /// step is admitted, work already in flight settles, and only a person
  /// resumes it.
  final bool paused;

  /// Who halted it, or '' when the bridge recorded no name. The bridge records
  /// "operator" for a pause nobody signed, so an empty value here is a bridge
  /// that said nothing.
  final String pausedBy;

  /// Why they halted it, in their own words, or '' when they gave none.
  final String pausedReason;

  /// The pause in one line for a person: who halted the factory and why, in the
  /// same words the bridge gives an item it holds.
  String? get pauseWords {
    if (!paused) return null;
    final by = pausedBy.trim().isEmpty ? 'operator' : pausedBy.trim();
    final why = pausedReason.trim();
    return why.isEmpty ? 'Paused by $by' : 'Paused by $by: $why';
  }
}

/// The route each role runs on for [item]: the newest approval's configuration,
/// or the draft's before anything is approved.
///
/// It is the same order the sheet states as "now", so what a person is shown
/// as the route in force is what they are moving away from.
Map<RouteRole, RouteSpec> routesOf(FactoryItem? item) {
  if (item == null) return const {};
  final config = item.approvals.isEmpty
      ? item.draft.config
      : item.approvals.last.config;
  return {
    RouteRole.implementer: RouteSpec.of(config.implementerRouting),
    RouteRole.reviewer: RouteSpec.of(config.reviewerRouting),
    RouteRole.followUpReviewer: RouteSpec.of(config.followUpReviewerRouting),
  };
}

/// Says how the order [code] left the floor, in the words the work item's strip
/// uses for an ending item. [item] is the ended order the model kept
/// ([FloorModel.departed]); an order the model does not know at all, filtered
/// out or no longer reported, is only said to be off the floor.
String departureWords(String code, FactoryItem? item) {
  if (item == null) return '$code is no longer on the floor';
  if (item.state == 'stopped') return '$code stopped and left the floor';
  // A discarded draft never ran and has no pull request, so it did not "close":
  // it was thrown away, and saying which it was is the whole point of the
  // separate state (factory-authoring 1 D1).
  if (item.state == 'discarded') {
    return '$code was discarded and left the floor';
  }
  final complete = item.completion?.status == 'complete';
  return complete
      ? '$code is complete and closed. It left the floor'
      : '$code is closed. It left the floor';
}

/// How many items need a person now, as [attentionLine] counts them: a
/// question, a stop or a failed merge, not one paused or ready to merge.
int needsYouOf(List<FloorOrderSummary> orders) {
  var needsYou = 0;
  for (final order in orders) {
    // A paused item waits for nobody, and one ready to merge is counted where
    // it is listed, not as needing the person.
    if (order.item.state == 'stopped' ||
        (order.item.state == 'ready' &&
            !mergeFailed(order.item) &&
            order.item.decision == null &&
            order.workerAsk == null &&
            order.planChange == null)) {
      continue;
    }
    if (order.status == ThreadStatus.needsYou) needsYou++;
  }
  return needsYou;
}

/// The Floor header's attention line (factory-legibility D10): counts that
/// are not zero, joined with " · ", or "Nothing on the floor" when all are.
///
/// It answers "what needs me?" rather than "how many are there?": an order
/// that needs the person, one waiting on checks and one running are each
/// counted once, and a running order whose item is `checking` is counted as
/// waiting on checks (its turn is over until the checks answer). Queued is the
/// exception: it counts every item the host has queued whether or not it also
/// needs the person, because how deep the queue is and what needs answering
/// now are different questions.
String attentionLine(List<FloorOrderSummary> orders) {
  final needsYou = needsYouOf(orders);
  var waiting = 0;
  var running = 0;
  var queued = 0;
  for (final order in orders) {
    final checking = order.item.state == 'checking';
    // A paused item waits for nobody, and one ready to merge is counted where
    // it is listed, not as needing the person.
    if (order.item.state == 'stopped' ||
        (order.item.state == 'ready' &&
            !mergeFailed(order.item) &&
            order.item.decision == null &&
            order.workerAsk == null &&
            order.planChange == null)) {
      continue;
    }
    if (order.status != ThreadStatus.needsYou && checking) {
      waiting++;
    }
    if (order.status == ThreadStatus.running && !checking) {
      running++;
    }
    if (order.item.state == 'queued') queued++;
  }
  final parts = <String>[
    if (needsYou > 0) '$needsYou need you',
    if (waiting > 0) '$waiting waiting on checks',
    if (running > 0) '$running running',
    if (queued > 0) '$queued queued',
  ];
  return parts.isEmpty ? 'Nothing on the floor' : parts.join(' · ');
}

/// Projects active factory items, independent agents, host capacities,
/// selection state and the host's queue into a [FloorModel].
///
/// [queueRows] are the queue's own rows in rank order (`QueueModel.rows`), and
/// [lanes] and [held] its lane count and how many an order holds now. Every
/// one is optional, so a host that has not been read has no lanes and nothing
/// waiting, and the Floor says so rather than claiming an empty queue.
///
/// [workerAgents] are the agents that are factory workers and [planProgress]
/// each item's plan-task progress by host and id; they give the rack's slots
/// what the worker is doing and how far along it is.
FloorModel buildFloorModel({
  required List<({String host, FactoryItem item})> items,
  required List<ThreadRef> independentAgents,
  required List<HostCapacity> hosts,
  required int needsYouCount,
  required int readyPullCount,
  List<QueueRow> queueRows = const [],
  int lanes = 0,
  int held = 0,
  String? queueHost,
  List<FactoryQueueNext>? queueNext,
  int? queueFree,
  SpendSummary? spend,
  String? projectFilter,
  String? selectedItemId,
  String? selectedItemHost,
  String? selectedNodeId,
  List<ThreadRef> workerAgents = const [],
  Map<(String, String), PlanTaskProgress> planProgress = const {},
  List<HealthRow> health = const [],
  Set<(String, String)> heldItems = const {},
  Map<(String, String), String> pausedItems = const {},
  Set<String> handoverHosts = const {},
  Map<(String, String), FactoryHold> holds = const {},
  List<FloorUnreadableRow> unreadable = const [],
  Map<(String, String), FactoryItemStatus> statuses = const {},
  List<FactoryHostCapacity> hostCapacities = const [],
  Map<String, int> hostLanes = const {},
  Map<String, DateTime> hostUnreachable = const {},
  Map<(String, String), List<FactorySignalInfo>> itemSignals = const {},
  Map<(String, String), MergePhase> merges = const {},
  DateTime? now,
  bool paused = false,
  String pausedBy = '',
  String pausedReason = '',
}) {
  final activeItems = [
    for (final entry in items)
      if (!isHistoricalItem(entry.item)) entry,
  ];

  // Today's merges stay on the Floor (floor-attention D1): the list shows what
  // finished today as well as what is open, because a merge is how a person
  // reads an item as done rather than stuck. [now] is the clock "today" is
  // measured against, and a caller that pins it pins the window with it.
  final clock = now ?? DateTime.now();
  final mergedToday = [
    for (final entry in items)
      if (isHistoricalItem(entry.item) && isMergedToday(entry.item, clock))
        entry,
  ];

  final projectSet = <String>{
    for (final entry in activeItems) projectName(entry.item.projectRoot),
  };
  final projects = projectSet.toList()
    ..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));

  final trimmedFilter = projectFilter?.trim();
  final activeFilter = (trimmedFilter == null || trimmedFilter.isEmpty)
      ? null
      : trimmedFilter;

  final filteredItems = activeFilter == null
      ? activeItems
      : [
          for (final entry in activeItems)
            if (projectName(entry.item.projectRoot) == activeFilter ||
                entry.item.projectRoot == activeFilter)
              entry,
        ];

  final mergedTodayForFilter = activeFilter == null
      ? mergedToday
      : [
          for (final entry in mergedToday)
            if (projectName(entry.item.projectRoot) == activeFilter ||
                entry.item.projectRoot == activeFilter)
              entry,
        ];

  // The queue's reason an order waits on the scheduler — a lane, a need, or a
  // not-alongside partner holding a lane — by id. The rows are queueHost's.
  final waitOf = <String, QueueRow>{
    for (final row in queueRows)
      if (waitsOnScheduler(row.waiting) ||
          waitsOnPerson(row.waiting) && row.ask != null)
        row.itemID: row,
  };
  final titles = <String, String>{
    for (final entry in items) entry.item.id: entry.item.title.trim(),
    for (final row in queueRows)
      if (row.title.trim().isNotEmpty) row.itemID: row.title.trim(),
  };
  String orderTitle(String id) {
    final name = titles[id] ?? '';
    if (name.isNotEmpty) return name;
    return id.trim().isEmpty ? 'a work item' : _orderCode(id);
  }

  // The Timeline's axis reaches back [floorMergedWindow] (D8), so its rows
  // include items merged on earlier days — which the list, showing today's
  // merges only (D1), does not carry. Without them a 3 d axis would omit an
  // item that merged yesterday afternoon, and the view's reads would never ask
  // for its timeline.
  final mergedRecently = [
    for (final entry in items)
      if (isHistoricalItem(entry.item) &&
          !(mergedAtOf(entry.item)
                  ?.isBefore(clock.subtract(floorMergedWindow)) ??
              true))
        entry,
  ];

  final mergedRecentlyForFilter = activeFilter == null
      ? mergedRecently
      : [
          for (final entry in mergedRecently)
            if (projectName(entry.item.projectRoot) == activeFilter ||
                entry.item.projectRoot == activeFilter)
              entry,
        ];

  FloorOrderSummary summarize(({String host, FactoryItem item}) entry) =>
      _summarize(
        entry.host,
        entry.item,
        held: heldItems.contains((entry.host, entry.item.id)),
        hold: holds[(entry.host, entry.item.id)],
        pauseWords: pausedItems[(entry.host, entry.item.id)],
        handover: handoverHosts.contains(entry.host),
        // A wait reason is the queue's own rule for an id, read from the host
        // that served the queue: an item on another host, or a Floor with no
        // queue at all, gets no wait words rather than another host's. With no
        // queue the rows are empty anyway, so both arms agree there.
        wait: queueHost == null || entry.host != queueHost
            ? null
            : waitOf[entry.item.id],
        itemStatus: statuses[(entry.host, entry.item.id)],
        signals: itemSignals[(entry.host, entry.item.id)] ?? const [],
        merge: merges[(entry.host, entry.item.id)],
        now: clock,
        title: orderTitle,
      );

  final allOrders = [
    for (final entry in [...filteredItems, ...mergedTodayForFilter])
      summarize(entry),
  ]..sort(_compareOrders);

  // Paused items, which the list shows apart from everything above.
  final pausedOrders = [
    for (final entry in items)
      if (entry.item.state == 'stopped' &&
          (activeFilter == null ||
              projectName(entry.item.projectRoot) == activeFilter ||
              entry.item.projectRoot == activeFilter))
        summarize(entry),
  ]..sort(_compareOrders);

  final timelineOrders = [
    for (final entry in [...filteredItems, ...mergedRecentlyForFilter])
      summarize(entry),
  ]..sort(_compareOrders);

  final grouped = <Stage, List<FloorOrderSummary>>{
    for (final stage in Stage.values) stage: <FloorOrderSummary>[],
  };
  for (final order in allOrders) {
    // An approved item waiting for a lane or for its needs has finished
    // planning: it is shown in the Queue view, not in the Plan station
    // (stageOf still names Plan for it, which the work item's strip draws).
    if (isQueuedOrder(order)) continue;
    grouped[order.stage]!.add(order);
  }
  final byStage = Map<Stage, List<FloorOrderSummary>>.unmodifiable({
    for (final stage in Stage.values)
      stage: List<FloorOrderSummary>.unmodifiable(grouped[stage]!),
  });

  final selectedOrder = _resolveSelectedOrder(
    allOrders,
    selectedItemId,
    selectedItemHost,
  );
  final selectedNode = _resolveSelectedNode(selectedOrder, selectedNodeId);
  final queueProjection = _projectQueue(
    queueRows,
    lanes: lanes,
    host: queueHost,
    heldItems: heldItems,
    statuses: statuses,
    now: clock,
    queueNext: queueNext,
    queueFree: queueFree,
  );

  return FloorModel(
    byStage: byStage,
    allOrders: List.unmodifiable(allOrders),
    pausedOrders: List.unmodifiable(pausedOrders),
    timelineOrders: List.unmodifiable(timelineOrders),
    selectedOrder: selectedOrder,
    selectedNode: selectedNode,
    rack: buildWorkerRack(
      items: activeItems,
      independentAgents: independentAgents,
      workerAgents: workerAgents,
      planProgress: planProgress,
    ),
    lanes: queueProjection.lanes,
    hostRacks: _buildHostRacks(
      items: items,
      queueRows: queueRows,
      lanes: lanes,
      queueHost: queueHost,
      hostCapacities: hostCapacities,
      hostLanes: hostLanes,
      hostUnreachable: hostUnreachable,
      statuses: statuses,
      heldItems: heldItems,
      now: clock,
    ),
    held: held,
    queueHost: queueHost,
    queue: queueProjection.waiting,
    queueNext: queueProjection.next,
    queueBlocked: queueProjection.blocked,
    queueNodes: queueProjection.nodes,
    queueEdges: queueProjection.edges,
    queueIsolated: queueProjection.isolated,
    queueGaps: queueProjection.gaps,
    hosts: List<HostCapacity>.unmodifiable(hosts),
    projects: List<String>.unmodifiable(projects),
    projectFilter: activeFilter,
    needsYouCount: needsYouCount,
    readyPullCount: readyPullCount,
    health: List<HealthRow>.unmodifiable(health),
    spend: spend,
    paused: paused,
    pausedBy: pausedBy,
    pausedReason: pausedReason,
    departed: {
      for (final entry in items)
        if (isHistoricalItem(entry.item))
          (entry.host, entry.item.id): entry.item,
    },
    unreadable: List.unmodifiable(unreadable),
  );
}

/// Groups the Floor's lanes by host (multi-host factory design H9, decision
/// 1): one group per host a multi-host factory runs, headed by the host's
/// name, its reachability and what its last capacity report says it can run.
///
/// A single-host factory has no groups: its rack is drawn exactly as it was.
/// The hosts are ordered as the home reads them — the hosts it reports
/// capacity for, then the hosts the operator gave lanes to, then the hosts
/// items are placed on.
List<FloorHostRack> _buildHostRacks({
  required List<({String host, FactoryItem item})> items,
  required List<QueueRow> queueRows,
  required int lanes,
  required String? queueHost,
  required List<FactoryHostCapacity> hostCapacities,
  required Map<String, int> hostLanes,
  required Map<String, DateTime> hostUnreachable,
  required Map<(String, String), FactoryItemStatus> statuses,
  required Set<(String, String)> heldItems,
  required DateTime now,
}) {
  // The host each item is placed on, as the home journalled it.
  final placed = <String, String>{
    for (final entry in items)
      if ((entry.item.placement?.name ?? '').trim().isNotEmpty)
        entry.item.id: entry.item.placement!.name!.trim(),
  };
  final order = <String>[];
  void add(String name) {
    final trimmed = name.trim();
    if (trimmed.isEmpty || order.contains(trimmed)) return;
    order.add(trimmed);
  }

  final capacityOf = <String, FactoryHostCapacity>{
    for (final cap in hostCapacities)
      if ((cap.host ?? '').trim().isNotEmpty) cap.host!.trim(): cap,
  };
  for (final name in capacityOf.keys) {
    add(name);
  }
  for (final name in hostLanes.keys) {
    add(name);
  }
  for (final name in placed.values) {
    add(name);
  }
  // One host is today's rack: no group heading is drawn for it.
  if (order.length < 2) return const <FloorHostRack>[];

  DateTime? unreachableSince(String host) {
    final known = hostUnreachable[host];
    if (known != null) return known;
    for (final status in statuses.values) {
      final reach = status.hostReach;
      if (reach == null || reach.host != host) continue;
      final since = DateTime.tryParse(reach.since);
      if (since != null) return since;
    }
    for (final row in queueRows) {
      final reach = row.entry.hostReach;
      if (reach == null || reach.host != host) continue;
      final since = DateTime.tryParse(reach.since);
      if (since != null) return since;
    }
    return null;
  }

  // The daemon that served the queue holds the statuses and the held set, and
  // the item's placement names the host the work runs on.
  final serving = queueHost ?? '';
  String hostOfRow(QueueRow row) => placed[row.itemID] ?? serving;

  return List<FloorHostRack>.unmodifiable(<FloorHostRack>[
    for (final host in order)
      () {
        final count = hostLanes[host] ?? (host == serving ? lanes : 0);
        final holding = [
          for (final row in queueRows)
            if (row.lane && hostOfRow(row) == host) row,
        ];
        return FloorHostRack(
          host: host,
          held: holding.length,
          unreachableSince: unreachableSince(host),
          capacity: capacityOf[host],
          lanes: List<FloorLaneSlot>.unmodifiable(<FloorLaneSlot>[
            for (var i = 0; i < count; i++)
              if (i < holding.length)
                _laneSlot(
                  holding[i],
                  number: i + 1,
                  host: host,
                  status: heldItems.contains((serving, holding[i].itemID))
                      ? ThreadStatus.idle
                      : ThreadStatus.running,
                  statusOf: statuses[(serving, holding[i].itemID)],
                  now: now,
                )
              else
                FloorLaneSlot(number: i + 1, host: host),
          ]),
        );
      }(),
  ]);
}

/// What the Floor's queue view draws: the rack's lanes, the waiting orders
/// with their reasons in words, and the edges between the queued and running
/// orders.
typedef _QueueProjection = ({
  List<FloorLaneSlot> lanes,
  List<FloorQueueRow> waiting,
  List<FloorQueueNextRow>? next,
  List<FloorQueueBlocked> blocked,
  List<FloorQueueNode> nodes,
  List<FloorQueueEdge> edges,
  List<FloorQueueIsolated> isolated,
  List<double> gaps,
});

_QueueProjection _projectQueue(
  List<QueueRow> rows, {
  required int lanes,
  required String? host,
  Set<(String, String)> heldItems = const {},
  Map<(String, String), FactoryItemStatus> statuses = const {},
  required DateTime now,
  List<FactoryQueueNext>? queueNext,
  int? queueFree,
}) {
  final titleOf = <String, String>{
    for (final row in rows) row.itemID: row.title,
  };
  String title(String id) {
    final name = titleOf[id]?.trim() ?? '';
    if (name.isNotEmpty) return name;
    return id.trim().isEmpty ? 'a work item' : id;
  }

  // One slot per lane: filled by the orders holding one, in rank order, and
  // empty after them. [held] is the queue's own count; the rows say which.
  final holding = [
    for (final row in rows)
      if (row.lane) row,
  ];
  final laneSlots = <FloorLaneSlot>[
    for (var i = 0; i < lanes; i++)
      if (i < holding.length)
        _laneSlot(
          holding[i],
          number: i + 1,
          host: host ?? '',
          status: heldItems.contains((host ?? '', holding[i].itemID))
              ? ThreadStatus.idle
              : ThreadStatus.running,
          statusOf: statuses[(host ?? '', holding[i].itemID)],
          now: now,
        )
      else
        FloorLaneSlot(number: i + 1, host: host ?? ''),
  ];

  // Up next is the bridge's claim order, in its own order and never derived
  // here. An old daemon that served no claim order leaves the section out.
  final freeCount =
      queueFree ?? (lanes - holding.length < 0 ? 0 : lanes - holding.length);
  final nextRows = queueNext == null
      ? null
      : <FloorQueueNextRow>[
          for (final (index, next) in queueNext.indexed)
            FloorQueueNextRow(
              rank: index + 1,
              itemID: next.itemID,
              code: _orderCode(next.itemID),
              title: title(next.itemID),
              step: _queueNextStep(
                next,
                state:
                    rows
                        .where((row) => row.itemID == next.itemID)
                        .map((row) => row.item?.state ?? '')
                        .firstOrNull ??
                    '',
              ),
              priority: _queueNextPriority(next, rows, title),
              nextPass: index < freeCount,
            ),
        ];

  // Blocked: every owned order waiting on something other than a lane or a
  // person, worded as what unblocks it.
  final blocked = <FloorQueueBlocked>[
    for (final row in rows)
      if (_isBlocked(row))
        FloorQueueBlocked(
          itemID: row.itemID,
          code: _orderCode(row.itemID),
          title: row.title,
          reason: _queueBlockedReason(row, title, now),
          status: _queueStatus(row),
          waitsOn: [
            for (final id in row.on)
              FloorQueueWaitOn(itemID: id, title: title(id)),
          ],
          priority: row.priority,
        ),
  ];

  final waitingRows = [
    for (final row in rows)
      if ((row.waiting ?? '').trim().isNotEmpty) row,
  ];
  final showTierGroup = waitingRows.any(
    (row) => row.priority.effective != FactoryPriority.normal,
  );
  final waiting = <FloorQueueRow>[
    for (final (index, row) in waitingRows.indexed)
      FloorQueueRow(
        itemID: row.itemID,
        code: _orderCode(row.itemID),
        title: row.title,
        rank: index + 1,
        reason: _queueReason(row, title, now),
        status: _queueStatus(row),
        priority: row.priority,
        showTierGroup: showTierGroup,
      ),
  ];

  // The nodes are the orders the scheduler is working on now: the ones
  // holding a lane and the ones waiting for one. The layout orders each
  // column to cross fewer lines, sizes the gaps by their lines and gives
  // every edge its track; an order with no edge at all leaves the graph for
  // the chips above it (factory queue page D3).
  final shown = [
    for (final row in rows)
      if (row.lane || (row.waiting ?? '').trim().isNotEmpty) row,
  ];
  final inGraph = {for (final row in shown) row.itemID};
  final rowOf = {for (final row in shown) row.itemID: row};
  final layout = layoutQueueGraph([
    for (final row in shown)
      QueueGraphItem(
        id: row.itemID,
        needs: [
          for (final need in row.needs)
            if (inGraph.contains(need)) need,
        ],
        notAlongside: [
          for (final other in row.notAlongside)
            if (inGraph.contains(other)) other,
        ],
      ),
  ]);
  final laneOf = <String, int>{
    for (final (index, row) in holding.indexed) row.itemID: index + 1,
  };
  final nodes = <FloorQueueNode>[];
  for (var layer = 0; layer < layout.columns.length; layer++) {
    for (final (index, id) in layout.columns[layer].indexed) {
      final row = rowOf[id];
      if (row == null) continue;
      nodes.add(
        FloorQueueNode(
          itemID: id,
          code: _orderCode(id),
          title: row.title,
          status: _queueNodeStatus(row),
          layer: layer,
          index: index,
          workerLabel: row.lane ? 'lane ${laneOf[id]}' : 'waiting',
          metricLabel: '',
          statusWord: _queueNodeStatusWord(row),
          chain: layout.chainOf(id).all,
        ),
      );
    }
  }
  final isolated = <FloorQueueIsolated>[
    for (final id in layout.isolated)
      if (rowOf[id] case final row?)
        FloorQueueIsolated(
          itemID: id,
          code: _orderCode(id),
          title: row.title,
          status: _queueStatus(row),
        ),
  ];
  final edges = <FloorQueueEdge>[
    for (final route in layout.routes)
      FloorQueueEdge(
        from: route.from,
        to: route.to,
        notAlongside: route.notAlongside,
        tracks: route.tracks,
      ),
  ];

  return (
    lanes: List<FloorLaneSlot>.unmodifiable(laneSlots),
    waiting: List<FloorQueueRow>.unmodifiable(waiting),
    next: nextRows == null
        ? null
        : List<FloorQueueNextRow>.unmodifiable(nextRows),
    blocked: List<FloorQueueBlocked>.unmodifiable(blocked),
    nodes: List<FloorQueueNode>.unmodifiable(nodes),
    edges: List<FloorQueueEdge>.unmodifiable(edges),
    isolated: List<FloorQueueIsolated>.unmodifiable(isolated),
    gaps: List<double>.unmodifiable(layout.gaps),
  );
}

/// What a node's dot shows (factory queue page D3): running while it holds a
/// lane, needs-you while its worker agent is parked on a request, blocked
/// (`err`, Ember's colour for a blocked thing) while it waits on anything but
/// a lane or a person, and idle while it waits for a lane.
ThreadStatus _queueNodeStatus(QueueRow row) {
  final status = _queueStatus(row);
  if (status != ThreadStatus.idle) return status;
  final waiting = (row.waiting ?? '').trim();
  if (waiting.isEmpty || waiting == 'lane' || waiting == 'person') {
    return ThreadStatus.idle;
  }
  return ThreadStatus.failed;
}

/// A node's status in the queue's words (factory queue page D3): running,
/// waiting for a lane, blocked, ready, needs you.
String _queueNodeStatusWord(QueueRow row) {
  if (row.lane) return 'Running';
  if (waitsOnPerson(row.waiting) && row.ask != null) return 'Needs you';
  return switch ((row.waiting ?? '').trim()) {
    '' => 'Ready',
    'lane' => 'Waiting for a lane',
    'person' => 'Waiting for you',
    _ => 'Blocked',
  };
}

/// One lane's slot, with the holder's step in words and how long it has held
/// the lane (factory queue page D2).
///
/// The step is the item's own state, worded by [queueStepWords]; the time held
/// is when the bridge said the holder's step began, falling back to its newest
/// effect's creation time when no status was served.
FloorLaneSlot _laneSlot(
  QueueRow row, {
  required int number,
  required String host,
  required ThreadStatus status,
  FactoryItemStatus? statusOf,
  required DateTime now,
}) {
  final item = row.item;
  final stateWords = queueStepWords((item?.state ?? '').trim());
  final since =
      _queueTimeOf(statusOf?.waitingSince) ??
      (item?.effects.isNotEmpty ?? false
          ? _queueTimeOf(item!.effects.last.createdAt)
          : null);
  return FloorLaneSlot(
    number: number,
    host: host,
    itemID: row.itemID,
    title: row.title,
    status: status,
    step: stateWords,
    heldFor: since == null ? '' : relativeAge(since, now),
    heldSince: since,
  );
}

/// The words for a claim-order step (factory queue page D2): the bridge's lane
/// step names, and the states an item holding a lane reports.
///
/// `repairing` refines a resume of the implementation: an item in that state
/// repairs after its checks, not a fresh implementation.
String queueStepWords(String step, {String state = ''}) => switch (step) {
  'spawn_implementer' => 'starts fresh',
  'spawn_reviewer' => 'starts the review',
  'resume_implementer' =>
    state == 'repairing'
        ? 'repairs after checks'
        : 'resumes the implementation',
  'resume_reviewer' => 'resumes for review',
  'implement' || 'implementing' => 'implementing',
  'review' || 'reviewing' => 'reviewing',
  'repairing' => 'repairing',
  'publish' => 'publishing the work',
  'seed' => 'preparing the checkout',
  'restack' => 'restacking',
  'update' => 'updating the branch',
  'create_pr' => 'opening the pull request',
  'set_ready' => 'marking the pull request ready',
  'set_draft' => 'returning the pull request to draft',
  'spawn' => 'starting a worker',
  'resume' => 'resuming the worker',
  final other when other.isNotEmpty => other.replaceAll('_', ' '),
  _ => '',
};

String _queueNextStep(FactoryQueueNext next, {required String state}) =>
    queueStepWords(next.step, state: state);

PriorityInfo _queueNextPriority(
  FactoryQueueNext next,
  List<QueueRow> rows,
  String Function(String) title,
) {
  QueueRow? row;
  for (final candidate in rows) {
    if (candidate.itemID == next.itemID) {
      row = candidate;
      break;
    }
  }
  return PriorityInfo.fromWire(
    priority: row?.entry.priority,
    effectivePriority: next.effectivePriority,
    inheritedFrom: row?.entry.inheritedFrom,
    inheritedFromTitle: row?.inheritedFromTitle,
  );
}

bool _isBlocked(QueueRow row) {
  final waiting = (row.waiting ?? '').trim();
  return waiting.isNotEmpty && waiting != 'lane' && waiting != 'person';
}

/// What unblocks a blocked order, in words (factory queue page D2): "Starts
/// when *title* is ready", "Not alongside *title*, which holds a lane",
/// "Ollama Cloud paused until 14:05", "Waits for disk", "Waits for an agent
/// slot", "Waits for CI".
String _queueBlockedReason(
  QueueRow row,
  String Function(String) title,
  DateTime now,
) {
  final names = [for (final id in row.on) title(id)];
  return switch ((row.waiting ?? '').trim()) {
    'need' =>
      names.isEmpty
          ? 'Starts when its needs are ready'
          : 'Starts when ${names.join(', ')} '
                '${names.length == 1 ? 'is' : 'are'} ready',
    'not_alongside' =>
      names.isEmpty
          ? 'Not alongside another work item holding a lane'
          : 'Not alongside ${names.join(', ')}, which '
                '${names.length == 1 ? 'holds' : 'hold'} a lane',
    'provider' => _blockedProviderReason(row.entry, now),
    'disk' => 'Waits for disk',
    'slot' => 'Waits for an agent slot',
    'ci' => 'Waits for CI',
    final other when other.isNotEmpty =>
      'Waits for ${other.replaceAll('_', ' ')}',
    _ => 'Waits',
  };
}

String _blockedProviderReason(FactoryQueueEntry entry, DateTime now) {
  final name = providerDisplayName(entry.provider ?? '');
  final who = name.isEmpty ? 'Provider' : name;
  final until = DateTime.tryParse(entry.until ?? '');
  return until == null
      ? '$who paused'
      : '$who paused until ${localClockLabel(until, now)}';
}

DateTime? _queueTimeOf(String? raw) {
  final text = (raw ?? '').trim();
  if (text.isEmpty) return null;
  final at = DateTime.tryParse(text);
  if (at == null || at.year <= 1) return null;
  return at;
}

/// Why a waiting order waits, in words: "Waiting for a lane", "Waiting for
/// *title*", "Waiting for *title* to finish (not run alongside)", "Waiting for
/// disk", "Waiting for an agent slot", "Waiting for CI", "Waiting for you".
///
/// A reason a newer bridge sent is shown as it names it rather than hidden.
String _queueReason(QueueRow row, String Function(String) title, DateTime now) {
  final names = [for (final id in row.on) title(id)];
  return switch ((row.waiting ?? '').trim()) {
    'lane' => 'Waiting for a lane',
    'need' =>
      names.isEmpty ? 'Waiting for a need' : 'Waiting for ${names.join(', ')}',
    'not_alongside' =>
      names.isEmpty
          ? 'Waiting for another work item to finish (not run alongside)'
          : 'Waiting for ${names.join(', ')} to finish (not run alongside)',
    'disk' => 'Waiting for disk',
    'held' => heldGroupTitle,
    'slot' => 'Waiting for an agent slot',
    'host' => _noEligibleHostReason(row.entry),
    'unreachable' => _unreachableHostReason(row.entry),
    'provider' => _providerReason(row.entry, now),
    'ci' => 'Waiting for CI',
    'person' => workerAskReason(row.ask),
    final other when other.isNotEmpty =>
      'Waiting for ${other.replaceAll('_', ' ')}',
    _ => 'Waiting',
  };
}

/// What a queue row's dot says: running while it holds a lane, idle while it
/// waits, and needs you when its worker agent is parked on a request only a
/// person answers, which it does from its lane.
ThreadStatus _queueStatus(QueueRow row) {
  if (waitsOnPerson(row.waiting) && row.ask != null) {
    return ThreadStatus.needsYou;
  }
  return row.lane ? ThreadStatus.running : ThreadStatus.idle;
}

/// A provider wait in words: "Waiting for Ollama Cloud, paused until 01:10".
/// A model provider's pause lasts an hour at most, but an external agent's
/// wait runs until its account's limit resets, days away, so the time is
/// labelled against [now] and carries a date when it is another day.
String _providerReason(FactoryQueueEntry entry, DateTime now) {
  final name = providerDisplayName(entry.provider ?? '');
  final until = DateTime.tryParse(entry.until ?? '');
  final who = name.isEmpty ? 'a paused model provider' : name;
  return until == null
      ? 'Waiting for $who'
      : 'Waiting for $who, paused until ${localClockLabel(until, now)}';
}

/// Why an order waits with no eligible host: the item's first spawn found no
/// host to place it on, so the words name what each host lacked (multi-host
/// factory design H5, decision 3).
String _noEligibleHostReason(FactoryQueueEntry entry) {
  final lacks = entry.lacks ?? const <String, List<String>>{};
  if (lacks.isEmpty) return 'Waiting for an eligible host';
  final parts = <String>[
    for (final host in lacks.keys)
      '$host lacks ${hostLacksWords(lacks[host] ?? const [])}',
  ];
  return 'No eligible host: ${parts.join('; ')}';
}

/// Why an order whose placed host the home cannot reach waits: it keeps its
/// placement and waits, and no effect is sent to it (multi-host factory
/// design H7, decision 1).
String _unreachableHostReason(FactoryQueueEntry entry) {
  final host = (entry.hostReach?.host ?? '').trim();
  return host.isEmpty
      ? 'Waiting for its host to answer'
      : 'Waiting for $host, which is unreachable';
}

/// A person wait in words: what the item's worker agent is asking, when it is
/// the worker that asks, else the plain "Waiting for you".
String workerAskReason(FactoryWorkerAsk? ask) {
  final text = (ask?.text ?? '').trim();
  return text.isEmpty ? 'Waiting for you' : 'Waiting for you: $text';
}

/// "Waiting for you: Approval within Argos", or null when [status] names no check a person
/// has to decide on.
String? awaitedCheckWords(FactoryItemStatus? status) {
  final check = status?.awaitedCheck;
  if (check == null) return null;
  final name = check.name.trim();
  return name.isEmpty ? 'Waiting for you' : 'Waiting for you: $name';
}

/// "Waiting for [name], which this project doesn't require", or null when
/// [status] names no pending check the plan does not expect (spec N3).
String? optionalCheckWords(FactoryItemStatus? status) {
  final check = status?.optionalCheck;
  if (check == null) return null;
  final name = check.key.name.trim();
  return name.isEmpty
      ? "Waiting for a check this project doesn't require"
      : "Waiting for $name, which this project doesn't require";
}

/// One order's card. [wait] is the queue's row for it when the queue says it
/// waits on the scheduler: nothing runs for it then, so it is idle however its
/// state reads, and its summary says what it waits for in words. [title] names
/// another order for those words. [itemStatus] is what the bridge derived about
/// the item, the source of its priority when it served one.
FloorOrderSummary _summarize(
  String host,
  FactoryItem item, {
  required bool held,
  FactoryHold? hold,
  String? pauseWords,
  bool handover = false,
  QueueRow? wait,
  FactoryItemStatus? itemStatus,
  List<FactorySignalInfo> signals = const [],
  MergePhase? merge,
  required DateTime now,
  required String Function(String) title,
}) {
  final merging = mergePhaseOf(item, known: merge) != null;
  // A merge the list is still showing keeps the stage it was asked at.
  final stage = merging ? Stage.ready : stageOf(item);
  final awaitedWords = awaitedCheckWords(itemStatus);
  final waiting = awaitedWords != null
      ? 'person'
      : wait?.waiting ?? itemStatus?.waitingOn;
  final paused = pauseWords?.trim().isNotEmpty ?? false;
  final status = merging
      ? ThreadStatus.ready
      : statusOfItem(item, held: held || paused, waiting: waiting);
  final dag = buildItemDag(item, held: held || paused, waiting: waiting);
  final doneSteps = dag.nodes
      .where((node) => node.status == ThreadStatus.ready)
      .length;
  final totalSteps = dag.nodes.length;

  final progressLabel = item.pRs.isNotEmpty
      ? '${item.pRs.length} ${item.pRs.length == 1 ? 'PR' : 'PRs'}'
      : roundLineOf(item) ?? 'Round ${item.rounds.length}';

  return FloorOrderSummary(
    host: host,
    item: item,
    merge: merge,
    code: _orderCode(item.id),
    projectName: projectName(item.projectRoot),
    stage: stage,
    status: status,
    doneSteps: doneSteps,
    totalSteps: totalSteps,
    progressLabel: progressLabel,
    summaryLabel: paused
        ? pauseWords!.trim()
        : _summaryLabel(
            item,
            stage,
            status,
            held,
            awaitedWords ??
                (wait == null ? null : _queueReason(wait, title, now)),
            hold,
          ),
    summaryStatus: paused
        ? ThreadStatus.idle
        : stage == Stage.checks &&
              item.decision == null &&
              ChecksProgress.of(item).hasFailure
        ? ThreadStatus.failed
        : status,
    dag: dag,
    held: held,
    hold: hold,
    pauseWords: paused ? pauseWords!.trim() : null,
    handover: handover,
    workerAsk: waitsOnPerson(waiting) ? wait?.ask : null,
    planChange: planChangeWaitingOn(item, itemStatus),
    priority: _priorityOf(
      own: itemStatus?.priority ?? item.priority,
      effective: itemStatus?.effectivePriority,
      inheritedFrom: itemStatus?.inheritedFrom,
      title: title,
    ),
    placedHost: (item.placement?.name ?? '').trim(),
    unreachableSince: _queueTimeOf(itemStatus?.hostReach?.since),
    hostLoss: _hostLossOf(item),
    signals: signals,
  );
}

/// The latest host loss the item's journal records, or null when no host was
/// recorded lost for it (multi-host factory design H7, decision 3).
FactoryHostLoss? _hostLossOf(FactoryItem item) {
  for (final event in item.history.reversed) {
    if (event.kind != 'host_lost') continue;
    final loss = event.hostLoss;
    if (loss != null) return loss;
  }
  return null;
}

/// What one host lacks, in words, from the host-lacks vocabulary the bridge
/// serves when an item is placed on no host (multi-host factory design H5,
/// decision 3).
String hostLacksWords(List<String> lacks) {
  if (lacks.isEmpty) return 'nothing the item needs';
  return <String>[
    for (final lack in lacks)
      switch (lack.trim()) {
        'unreachable' => 'reachability',
        'capacity' => 'capacity',
        'lanes' => 'a free lane',
        'grant' => 'a grant',
        'project' => 'the project',
        'workspace' => 'the workspace',
        'disk' => 'disk above its floor',
        'memory' => 'memory above its floor',
        final other when other.isNotEmpty => other.replaceAll('_', ' '),
        _ => 'capacity',
      },
  ].join(', ');
}

/// What a lost host's item lost, in words (multi-host factory design H7,
/// decision 3): the host the home recorded lost and why, the workers it lost
/// there, and what their work left unpublished.
String hostLossWords(FactoryHostLoss loss) {
  final host = loss.host.trim().isEmpty ? 'its host' : loss.host.trim();
  final reason = (loss.reason ?? '').trim();
  final parts = <String>[reason.isEmpty ? 'Lost $host' : 'Lost $host: $reason'];
  final workers = loss.workers ?? const <FactoryWorker>[];
  if (workers.length == 1) parts.add('1 worker lost');
  if (workers.length > 1) parts.add('${workers.length} workers lost');
  final unpublished = loss.unpublished;
  if (unpublished != null) parts.add(unpublishedWords(unpublished));
  if (loss.revoked == true) parts.add('its grant was revoked');
  return parts.join(' · ');
}

/// What a lost host had produced and the home had not published, in words:
/// the head the home had published against the head the worker produced.
String unpublishedWords(FactoryUnpublished unpublished) {
  final head = _shortSHA(unpublished.headSHA ?? '');
  final published = _shortSHA(unpublished.published ?? '');
  if (head.isEmpty) return 'unpublished work';
  if (published.isEmpty) return 'unpublished $head';
  return 'unpublished $head (published $published)';
}

String _shortSHA(String raw) {
  final trimmed = raw.trim();
  if (trimmed.length <= 7) return trimmed;
  return trimmed.substring(0, 7);
}

/// One item's priority from the bridge's own fields: its status when the
/// bridge served one, else its own stored tier. The effective tier and donor
/// come from the bridge alone — nothing here walks `needs` a second time.
PriorityInfo _priorityOf({
  required String? own,
  String? effective,
  String? inheritedFrom,
  required String Function(String) title,
}) {
  final donor = (inheritedFrom ?? '').trim();
  return PriorityInfo.fromWire(
    priority: own,
    effectivePriority: effective,
    inheritedFrom: inheritedFrom,
    inheritedFromTitle: donor.isEmpty ? null : title(donor),
  );
}

String _orderCode(String id) {
  final trimmed = id.trim().toUpperCase();
  if (trimmed.length <= 6) return trimmed;
  return trimmed.substring(0, 6);
}

String _summaryLabel(
  FactoryItem item,
  Stage stage,
  ThreadStatus status,
  bool held,
  String? waitWords, [
  FactoryHold? hold,
]) {
  final decision = item.decision;
  if (decision != null) {
    final question = decision.question.trim();
    if (question.isNotEmpty) return question;
    final reason = localTimesIn(decision.reason.trim());
    if (reason.isNotEmpty) return reason;
    return 'Decision needed';
  }
  // What the item is doing about a conflict, or that its merge failed, is the
  // most useful thing the card can say: the stage's own words would say the
  // checks are pending, or that the work is ready, and neither is true.
  if (conflictOfItem(item)?.state == ConflictState.repairing) {
    return conflictRepairingWords;
  }
  if (stage == Stage.ready && activeMergeOf(item) != null) {
    return 'Merging';
  }
  if (stage == Stage.ready && stoppedMergeOf(item) != null) {
    return 'Merge failed';
  }
  if (stage == Stage.ready) {
    final receipt = completionReceiptOf(item);
    if (receipt != null) return receipt.merged ? 'Merged' : 'Complete';
  }
  if (held) {
    final words = heldWords(hold);
    if (endStateWord(item, held: true, hold: hold) == words) {
      return words;
    }
  }
  // An order the scheduler holds back says why, not the stage it is at:
  // "Reviewing" on an order whose reviewer has finished and whose implementer
  // waits for a partner's lane reads as work in progress.
  if (waitWords != null && status == ThreadStatus.idle) return waitWords;
  // A worker parked on a request says what it asks: the item is the person's
  // although it holds no decision, and "Reviewing" would read as progress.
  if (waitWords != null && status == ThreadStatus.needsYou) return waitWords;
  if (item.state == 'repairing' || status == ThreadStatus.failed) {
    final config = item.approvals.isEmpty
        ? item.draft.config
        : item.approvals.last.config;
    return roundLineOf(item) ??
        'Repair ${item.rounds.length}/${config.maxRounds}';
  }
  return switch (stage) {
    Stage.plan => item.state == 'draft' ? 'Draft' : 'Planning',
    Stage.implement => 'Implementing',
    Stage.checks =>
      checksWaitIsLong(item)
          ? checksWaitLongWords
          : ChecksProgress.of(item).words,
    // The reviewer starts when the factory pushes, so the checks of the head it
    // reads may still be running: the card says both (design C3, decision 5).
    Stage.review =>
      checksRunBesideReview(item) ? reviewingWithChecksWords : 'Reviewing',
    Stage.ready => 'Ready',
  };
}

int _compareOrders(FloorOrderSummary a, FloorOrderSummary b) {
  final byRank = _statusRank(a.status).compareTo(_statusRank(b.status));
  if (byRank != 0) return byRank;
  final byTime = lastActiveOfItem(b.item).compareTo(lastActiveOfItem(a.item));
  if (byTime != 0) return byTime;
  final byHost = a.host.compareTo(b.host);
  if (byHost != 0) return byHost;
  return a.item.id.compareTo(b.item.id);
}

int _statusRank(ThreadStatus status) => switch (status) {
  ThreadStatus.needsYou => 0,
  ThreadStatus.failed => 1,
  ThreadStatus.running => 2,
  ThreadStatus.ready => 3,
  ThreadStatus.idle => 4,
};

FloorOrderSummary? _resolveSelectedOrder(
  List<FloorOrderSummary> orders,
  String? selectedItemId, [
  String? selectedItemHost,
]) {
  if (orders.isEmpty) return null;
  if (selectedItemId != null) {
    // A selection that names its host is matched by the pair: two hosts can
    // hold the same reading id, and a link to one of them must not dock the
    // other (floor-attention D6, D10).
    for (final order in orders) {
      if (order.item.id != selectedItemId) continue;
      if (selectedItemHost == null || order.host == selectedItemHost) {
        return order;
      }
    }
    // A selection that named its host and found nothing is the selection of an
    // item this view does not hold: filtered out, or on a host the floor is not
    // showing. Nothing is selected rather than another host's same-reading
    // item — docking a twin while the address names the other host is worse
    // than opening none — and the shell works out from the unfiltered store
    // whether the item still exists at all.
    if (selectedItemHost != null) return null;
  }
  for (final order in orders) {
    if (order.status == ThreadStatus.needsYou) return order;
  }
  for (final order in orders) {
    if (order.status == ThreadStatus.failed) return order;
  }
  return orders.first;
}

/// Whether [order] is approved and waiting in the queue: it is listed in the
/// Queue view, and no assembly-line station draws it.
bool isQueuedOrder(FloorOrderSummary order) => order.item.state == 'queued';

/// The stage the inspector describes for [order]: the node whose id is
/// `order.dag.defaultSelectedId` (a pending decision, else a failed stage, else
/// a running one, else the last), else the first node, or null when the order
/// has no nodes.
FloorDagNode? currentStageNode(FloorOrderSummary order) {
  final nodes = order.dag.nodes;
  if (nodes.isEmpty) return null;
  final defaultId = order.dag.defaultSelectedId;
  if (defaultId != null) {
    for (final node in nodes) {
      if (node.id == defaultId) return node;
    }
  }
  return nodes.first;
}

FloorDagNode? _resolveSelectedNode(
  FloorOrderSummary? order,
  String? selectedNodeId,
) {
  if (order == null) return null;
  final nodes = order.dag.nodes;
  if (nodes.isEmpty) return null;
  if (selectedNodeId != null) {
    for (final node in nodes) {
      if (node.id == selectedNodeId) return node;
    }
  }
  final defaultId = order.dag.defaultSelectedId;
  if (defaultId != null) {
    for (final node in nodes) {
      if (node.id == defaultId) return node;
    }
  }
  return nodes.first;
}

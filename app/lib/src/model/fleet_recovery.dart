import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

// The recovery types reach their screens through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show
        AgentRecovery,
        DaemonRecovery,
        RecoveryAction,
        RecoveryState,
        TurnState;

/// One retained agent's recovery as a surface shows it: what the daemon is
/// doing with the record, in the operator's words, and the one thing the
/// operator can do about it.
///
/// It is a plain value the screens take as data (design-system.md §5): the
/// words are decided here, once, so every surface says the same thing about
/// the same state.
@immutable
class RecoveryRow {
  const RecoveryRow({
    required this.agentId,
    required this.title,
    required this.state,
    this.reason = '',
    this.checkout = '',
    this.lastTurn,
    this.action = RecoveryAction.recoveryActionNone,
  });

  /// The agent's id: what a resume is sent for.
  final String agentId;

  /// What the agent is called, so a row names work rather than an id.
  final String title;

  final RecoveryState state;

  /// The daemon's own words for why it is in [state].
  final String reason;

  /// The checkout whose files survive, so an operator can find unpublished
  /// work (F01). Empty when the daemon named none.
  final String checkout;

  /// What is known about the turn the restart lost, or null when the daemon
  /// said nothing (an older daemon, or an agent that lost none).
  final TurnState? lastTurn;

  /// The one recovery operation available now.
  final RecoveryAction action;

  /// Whether the operator has something to send: only an explicit resume is
  /// theirs. A waiting or recovering record is the fleet's to move.
  bool get canResume => action == RecoveryAction.recoveryActionResume;

  /// The state in the operator's words. A state this build does not know is
  /// reported as in recovery rather than guessed at.
  String get stateWord => switch (state) {
    RecoveryState.recoveryWaiting => 'Waiting for capacity',
    RecoveryState.recoveryRecovering => 'Recovering',
    RecoveryState.recoveryPaused => 'Paused',
    RecoveryState.recoveryReady => 'Ready',
    RecoveryState.recoveryNeedsIntervention => 'Needs intervention',
    RecoveryState.unknown => 'In recovery',
  };

  /// What is known about the lost turn, or '' when nothing was said. A lost
  /// turn is never reported as finished: it was interrupted, or it is unknown.
  String get lastTurnWord => switch (lastTurn) {
    TurnState.turnInterrupted => 'The turn it was running was interrupted.',
    TurnState.turnUnknown || TurnState.unknown || null => '',
  };

  /// The row's second line: the daemon's reason, or what the state means when
  /// it gave none.
  String get detail => reason.isNotEmpty ? reason : stateWord;
}

/// Every agent the bridge reported recovery for, in the order it reported
/// them.
///
/// An agent carrying no recovery block is not in recovery and has no row: an
/// older daemon omits the block entirely, and that absence means "nothing to
/// report" rather than "ready" (plan 1.3). A surface therefore never invents
/// recovery for an agent that never lost its runtime.
List<RecoveryRow> recoveryRows(Iterable<AgentStatus> agents) => [
  for (final agent in agents)
    if (agent.recovery case final recovery?)
      RecoveryRow(
        agentId: agent.id,
        title: agent.name?.trim().isNotEmpty == true
            ? agent.name!.trim()
            : (agent.title?.trim().isNotEmpty == true
                  ? agent.title!.trim()
                  : agent.id),
        state: recovery.state,
        reason: recovery.reason ?? '',
        checkout: recovery.checkout ?? '',
        lastTurn: recovery.lastTurn,
        action: recovery.action ?? RecoveryAction.recoveryActionNone,
      ),
];

/// The fleet's capacity as the daemon reported it, in the operator's words:
/// how many agents may run at once and how much retained work stands in each
/// state.
@immutable
class RecoveryCapacity {
  const RecoveryCapacity({
    required this.capacity,
    required this.running,
    required this.waiting,
    required this.recovering,
    required this.paused,
    required this.ready,
    required this.needsIntervention,
  });

  /// A fleet-wide summary, or null when the daemon reported none: an older
  /// daemon, or one that never restarted with work retained.
  static RecoveryCapacity? of(DaemonRecovery? recovery) => recovery == null
      ? null
      : RecoveryCapacity(
          capacity: recovery.capacity,
          running: recovery.running,
          waiting: recovery.waiting,
          recovering: recovery.recovering,
          paused: recovery.paused,
          ready: recovery.ready,
          needsIntervention: recovery.needsIntervention,
        );

  /// How many agents may run at once; 0 means the fleet is unbounded.
  final int capacity;
  final int running;
  final int waiting;
  final int recovering;
  final int paused;
  final int ready;
  final int needsIntervention;

  /// The whole fleet in one line: capacity first, because it is why a record
  /// waits.
  String get words {
    final slots = capacity <= 0
        ? 'no slot limit'
        : '$running of $capacity slots in use';
    return [
      slots,
      if (waiting > 0) '$waiting waiting',
      if (recovering > 0) '$recovering recovering',
      if (paused > 0) '$paused paused',
      if (ready > 0) '$ready ready',
      if (needsIntervention > 0) '$needsIntervention need you',
    ].join(' · ');
  }
}

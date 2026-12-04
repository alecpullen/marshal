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

  /// Whether pausing it is the operator's to send. The fleet can park what it
  /// holds or is about to hold — a record waiting for capacity, or one it
  /// brought back — while one it already parked has nothing left to park, one
  /// it is bringing back is the fleet's to finish, and one it could not prove
  /// either way has no runtime at all: that record's action is the resume.
  bool get canPause => switch (state) {
    RecoveryState.recoveryWaiting || RecoveryState.recoveryReady => true,
    RecoveryState.recoveryPaused ||
    RecoveryState.recoveryRecovering ||
    RecoveryState.recoveryNeedsIntervention ||
    RecoveryState.unknown => false,
  };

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

/// The capability a daemon advertises when it serves the operator's explicit
/// pause and resume (contract.CapabilityRecoveryControl, web/bridge's
/// daemoninfo.go).
const recoveryControlCapability = 'recoveryControl';

/// Whether a daemon that reported [capabilities] serves the control.
///
/// The routes are additive: a daemon older than them lists no capability, and
/// the surface hides the control rather than offering a button that would
/// answer 404.
bool daemonOffersRecoveryControl(Iterable<String>? capabilities) =>
    capabilities?.contains(recoveryControlCapability) ?? false;

/// The delay the bridge asks for when it answers a lifecycle write 503: its
/// `Retry-After: 2` (web/bridge/http.go's writeErr). The typed client reports
/// the status and the daemon's own words rather than response headers, so the
/// hint a surface uses is the one the daemon documents.
const recoveryRetryHint = Duration(seconds: 2);

/// Where one pause or resume the operator sent stands.
enum RecoverySendState {
  /// The request is in flight, and nothing has come back yet.
  sending,
  /// The daemon accepted it. Its answer is the agent's new row.
  accepted,
  /// The daemon refused it: the action does not apply to this agent's state,
  /// and its own words say why.
  conflict,
  /// The record's start-up recovery is still driving it. The same request
  /// succeeds once the attempt settles, so it is worth sending again after
  /// [RecoverySend.retryAfter].
  stillRecovering,
  /// The daemon could not be asked: it predates the routes, or answered
  /// something the control cannot read.
  unavailable,
}

/// One pause or resume the operator sent, in the operator's words.
///
/// The panel takes it as a value (design-system.md §5): the words are decided
/// here, once, so an accepted action, a refusal in the bridge's own words and
/// a retry hint read the same wherever they are shown.
@immutable
class RecoverySend {
  const RecoverySend({
    required this.agentId,
    required this.pause,
    required this.state,
    this.detail = '',
    this.retryAfter,
  });

  /// One send still in flight, before any answer arrived.
  const RecoverySend.sending({required this.agentId, required this.pause})
    : state = RecoverySendState.sending,
      detail = '',
      retryAfter = null;

  /// The send [status] — the HTTP answer a failed pause or resume came back
  /// with — left it in. `detail` is the bridge's own words for a refusal.
  factory RecoverySend.refused(
    String agentId, {
    required bool pause,
    required int status,
    String detail = '',
  }) => RecoverySend(
    agentId: agentId,
    pause: pause,
    state: switch (status) {
      409 => RecoverySendState.conflict,
      503 => RecoverySendState.stillRecovering,
      _ => RecoverySendState.unavailable,
    },
    // A 404 is a daemon older than the routes rather than a refusal, and its
    // message is a bare "404 page not found": the panel says what that means
    // instead of showing it.
    detail: status == 404 ? '' : detail,
    retryAfter: status == 503 ? recoveryRetryHint : null,
  );

  /// The agent the operator acted on.
  final String agentId;

  /// Whether this was a pause rather than a resume, so the words name the
  /// action the operator actually sent.
  final bool pause;

  final RecoverySendState state;

  /// The bridge's own words, when it gave any: what a refusal says, as it is.
  final String detail;

  /// How long to wait before sending the same request again, when the daemon
  /// hinted one — the record is still recovering and nothing was changed.
  final Duration? retryAfter;

  /// Whether the request is in flight, so the control that sent it waits
  /// rather than sending it twice.
  bool get sending => state == RecoverySendState.sending;

  /// Whether the same request is worth sending again after [retryAfter]: the
  /// daemon changed nothing, and its recovery will settle.
  bool get retryable => state == RecoverySendState.stillRecovering;

  /// The one line the panel shows for it. Empty while the request is in
  /// flight and after it was accepted: the row itself says what happened,
  /// because it is the daemon's answer.
  String get words => switch (state) {
    RecoverySendState.sending => pause ? 'Pausing…' : 'Resuming…',
    RecoverySendState.accepted => '',
    RecoverySendState.conflict =>
      detail.isNotEmpty ? detail : 'The daemon will not do that to this record now.',
    RecoverySendState.stillRecovering =>
      'Still recovering — the daemon asks to try again in '
          '${retryAfter?.inSeconds ?? recoveryRetryHint.inSeconds}s.',
    RecoverySendState.unavailable =>
      detail.isNotEmpty
          ? detail
          : 'This daemon has no pause or resume; update it to control recovery.',
  };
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

import '../kit/kit.dart';
import '../../model/fleet_recovery.dart';

/// Where the daemon left each retained agent, and what survived (F01, F02;
/// remote-studio plan 1.3).
///
/// It is the operator's read of a restart: which records wait for capacity,
/// which are paused, which are coming back, which came back, and which the
/// daemon could not prove either way. A record it could not prove carries the
/// checkout whose files survived and a Resume, so unseen work is never lost
/// behind an outage.
///
/// It takes its data as a value (design-system.md §5): the rows are decided by
/// `model/fleet_recovery.dart`, and this screen only says them.
class FleetRecoveryPanel extends StatelessWidget {
  const FleetRecoveryPanel({
    super.key,
    this.rows = const [],
    this.capacity,
    this.state,
    this.staleAge,
    this.host,
    this.lastSeen,
    this.onResume,
    this.onRetry,
    this.onOpen,
  });

  /// The agents the daemon reported recovery for, in its order.
  final List<RecoveryRow> rows;

  /// The fleet's capacity and its count per state, or null when the daemon
  /// reported none (an older daemon, or one that never restarted with work
  /// retained).
  final RecoveryCapacity? capacity;

  /// The §7 state the screen is in, or null for its data.
  final StateKind? state;

  /// How old the shown rows are, when [state] is [StateKind.stale].
  final String? staleAge;

  /// The host whose records these are, and when it was last seen: named when
  /// it is unreachable or the page is signed out.
  final String? host;
  final String? lastSeen;

  /// Resume one record: the same record, session and checkout, never the
  /// prompt it was started with.
  final void Function(String agentId)? onResume;

  /// Read the recovery state again.
  final VoidCallback? onRetry;

  /// Open one record: what the agent was asked, and its history.
  final void Function(String agentId)? onOpen;

  @override
  Widget build(BuildContext context) {
    return PageBody(
      title: 'Recovery',
      subtitle: 'Where the daemon left each retained agent, and what survived',
      width: PageWidth.list,
      children: _content(context),
    );
  }

  List<Widget> _content(BuildContext context) {
    switch (state) {
      case StateKind.loading:
        return const [StateMessage.loading()];
      case StateKind.planned:
        return const [
          StateMessage.planned(
            name: 'Nothing retained',
            note: 'A record appears once the daemon has one to bring back.',
          ),
        ];
      case StateKind.empty:
        return [
          StateMessage.empty(
            message: 'No agent is in recovery',
            action: _retry(),
          ),
        ];
      case StateKind.error:
        return [
          StateMessage.error(
            message: 'The recovery state could not be read',
            retry: _retry(),
          ),
        ];
      case StateKind.unauthorized:
        return [StateMessage.unauthorized(host: host)];
      case StateKind.unavailable:
        return [
          StateMessage.unavailable(
            host: host ?? 'The host',
            lastSeen: lastSeen,
          ),
        ];
      case StateKind.stale:
        return [
          StateMessage.stale(age: staleAge ?? '', detail: _capacityWords()),
          const SizedBox(height: Space.s12),
          ..._rows(context),
        ];
      case null:
        return _rows(context);
    }
  }

  StateAction _retry() => StateAction('Try again', onTap: onRetry ?? () {});

  /// What the fleet can say when it has rows: its capacity, or — when it
  /// reported none — nothing, so the screen never invents a slot limit.
  String? _capacityWords() {
    final capacity = this.capacity;
    if (capacity == null) return null;
    return capacity.words;
  }

  List<Widget> _rows(BuildContext context) {
    if (rows.isEmpty) {
      return [
        StateMessage.empty(
          message: 'No agent is in recovery',
          action: _retry(),
        ),
      ];
    }
    final e = Ember.of(context);
    final capacity = _capacityWords();
    return [
      if (capacity != null) ...[
        Label('Fleet', count: rows.length),
        const SizedBox(height: Space.s4),
        Text(capacity, style: e.small.tint(e.muted)),
      ] else ...[
        Label('Retained agents', count: rows.length),
      ],
      const SizedBox(height: Space.s8),
      for (var i = 0; i < rows.length; i++) ...[
        if (i > 0) const SizedBox(height: Space.s8),
        _RecoveryCard(row: rows[i], onResume: onResume, onOpen: onOpen),
      ],
    ];
  }
}

/// One retained agent: what the daemon is doing with it, why, what survived,
/// and the one thing the operator can do.
class _RecoveryCard extends StatelessWidget {
  const _RecoveryCard({required this.row, this.onResume, this.onOpen});

  final RecoveryRow row;
  final void Function(String agentId)? onResume;
  final void Function(String agentId)? onOpen;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final onResume = this.onResume;
    final onOpen = this.onOpen;
    final detail = row.detail;
    final checkout = row.checkout;
    final lostTurn = row.lastTurnWord;
    final resume = row.canResume && onResume != null;
    return Box(
      tone: row.state == RecoveryState.recoveryNeedsIntervention
          ? BoxTone.attention
          : BoxTone.plain,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Text(
                  row.title,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: e.bodyStrong,
                ),
              ),
              const SizedBox(width: Space.s12),
              Pill(row.stateWord),
            ],
          ),
          const SizedBox(height: Space.s4),
          Text(detail, style: e.small.tint(e.muted)),
          if (lostTurn.isNotEmpty) ...[
            const SizedBox(height: Space.s4),
            Text(lostTurn, style: e.small.tint(e.warn)),
          ],
          if (checkout.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Text(
              checkout,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: e.monoSmall.tint(e.faint),
            ),
          ],
          if (resume || onOpen != null) ...[
            const SizedBox(height: Space.s12),
            Row(
              children: [
                if (resume) Btn('Resume', onTap: () => onResume(row.agentId)),
                if (resume && onOpen != null) const SizedBox(width: Space.s8),
                if (onOpen != null) Btn('Open', onTap: () => onOpen(row.agentId)),
              ],
            ),
          ],
        ],
      ),
    );
  }
}

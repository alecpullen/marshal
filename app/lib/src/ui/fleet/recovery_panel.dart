import 'dart:async';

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
    this.onPause,
    this.onRetry,
    this.onOpen,
    this.send,
    this.canControl = false,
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

  /// Pause one record: it parks a record the fleet holds or is about to hold,
  /// and its checkout survives.
  final void Function(String agentId)? onPause;

  /// Read the recovery state again.
  final VoidCallback? onRetry;

  /// Open one record: what the agent was asked, and its history.
  final void Function(String agentId)? onOpen;

  /// The last pause or resume the operator sent, and where it stands: the
  /// control waits while one is in flight, and says what the daemon answered
  /// when it is not the row itself that did.
  final RecoverySend? send;

  /// Whether the daemon serves the control at all ([daemonOffersRecoveryControl]
  /// over the capabilities GET /api/daemon reported). A daemon older than the
  /// routes hides it rather than offering a button that answers 404.
  final bool canControl;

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
        _RecoveryCard(
          row: rows[i],
          canControl: canControl,
          send: send?.agentId == rows[i].agentId ? send : null,
          onResume: onResume,
          onPause: onPause,
          onOpen: onOpen,
        ),
      ],
    ];
  }
}

/// One retained agent: what the daemon is doing with it, why, what survived,
/// and the operations the operator has.
class _RecoveryCard extends StatelessWidget {
  const _RecoveryCard({
    required this.row,
    required this.canControl,
    required this.send,
    this.onResume,
    this.onPause,
    this.onOpen,
  });

  final RecoveryRow row;

  /// Whether the daemon serves the control, so the card offers none against a
  /// daemon that would answer 404.
  final bool canControl;

  /// The send that concerns this record, or null when it concerns another.
  final RecoverySend? send;

  final void Function(String agentId)? onResume;
  final void Function(String agentId)? onPause;
  final void Function(String agentId)? onOpen;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final onResume = this.onResume;
    final onPause = this.onPause;
    final onOpen = this.onOpen;
    final send = this.send;
    // One action is in flight for this record: the control waits rather than
    // sending the same request twice, and says so.
    final busy = send?.sending ?? false;
    final detail = row.detail;
    final checkout = row.checkout;
    final lostTurn = row.lastTurnWord;
    final resume = canControl && row.canResume && onResume != null;
    final pause = canControl && row.canPause && onPause != null;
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
          if (resume || pause || onOpen != null) ...[
            const SizedBox(height: Space.s12),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                if (resume)
                  Tip(
                    // The consequence, not the label: a resume restores what
                    // survived and does not repeat the request that was lost.
                    message:
                        'Restores this record, its transcript and its checkout. '
                        'The prompt it was started with is not sent again.',
                    child: Btn(
                      busy && send?.pause == false ? 'Resuming…' : 'Resume',
                      onTap: busy ? null : () => onResume(row.agentId),
                    ),
                  ),
                if (pause)
                  Btn(
                    busy && send?.pause == true ? 'Pausing…' : 'Pause',
                    onTap: busy ? null : () => onPause(row.agentId),
                  ),
                if (onOpen != null)
                  Btn('Open', onTap: () => onOpen(row.agentId)),
              ],
            ),
          ],
          if (send != null && send.words.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            _SendLine(
              send: send,
              onRetry: () => send.pause
                  ? onPause?.call(row.agentId)
                  : onResume?.call(row.agentId),
            ),
          ],
        ],
      ),
    );
  }
}

/// What became of one pause or resume, and the retry a still-recovering answer
/// asks for: the daemon changed nothing, so the same request is sent again
/// once the delay it hinted has passed.
///
/// It is a widget of its own because the retry is the only state in this
/// screen: everything else it shows is a value it was handed.
class _SendLine extends StatefulWidget {
  const _SendLine({required this.send, required this.onRetry});

  final RecoverySend send;
  final VoidCallback onRetry;

  @override
  State<_SendLine> createState() => _SendLineState();
}

class _SendLineState extends State<_SendLine> {
  Timer? _retry;

  @override
  void initState() {
    super.initState();
    _arm();
  }

  @override
  void didUpdateWidget(covariant _SendLine old) {
    super.didUpdateWidget(old);
    if (old.send.state != widget.send.state) _arm();
  }

  /// Arms the one retry a still-recovering answer is worth, and none
  /// otherwise: a conflict or an accepted answer has nothing to retry.
  void _arm() {
    _retry?.cancel();
    _retry = null;
    if (!widget.send.retryable) return;
    _retry = Timer(widget.send.retryAfter ?? recoveryRetryHint, () {
      if (mounted) widget.onRetry();
    });
  }

  @override
  void dispose() {
    _retry?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final warn = switch (widget.send.state) {
      RecoverySendState.conflict ||
      RecoverySendState.stillRecovering ||
      RecoverySendState.unavailable => true,
      RecoverySendState.sending || RecoverySendState.accepted => false,
    };
    return Text(
      widget.send.words,
      style: e.small.tint(warn ? e.warn : e.muted),
    );
  }
}

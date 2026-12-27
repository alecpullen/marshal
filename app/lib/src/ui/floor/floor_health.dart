import 'dart:async';

import 'package:flutter/services.dart';

import '../../model/floor_model.dart';
import '../kit/kit.dart';
import '../kit/press.dart';

/// The factory's own troubles above Work's list (health cards H3 to H6): the
/// worst first, two of them until a person asks for the rest. Draws nothing
/// when [rows] is empty.
class FloorHealthCards extends StatefulWidget {
  const FloorHealthCards({
    super.key,
    required this.rows,
    this.onOpenHostUpdate,
    this.onPause,
    this.onOpenItem,
  });

  final List<HealthRow> rows;
  final void Function(String host)? onOpenHostUpdate;

  /// Opens the sheet that asks before running work is paused.
  final void Function(HealthPause pause)? onPause;

  /// Opens the work item a row is about, on the host that reported it.
  final void Function(String host, String id)? onOpenItem;

  @override
  State<FloorHealthCards> createState() => _FloorHealthCardsState();
}

/// How many cards are drawn before "Show N more".
const floorHealthCardsShown = 2;

class _FloorHealthCardsState extends State<FloorHealthCards> {
  bool _open = false;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (widget.rows.isEmpty) return const SizedBox.shrink();
    final shown = _open
        ? widget.rows
        : widget.rows.take(floorHealthCardsShown).toList();
    final more = widget.rows.length - floorHealthCardsShown;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (final (index, row) in shown.indexed) ...[
          if (index > 0) const SizedBox(height: Space.s8),
          _card(row),
        ],
        if (more > 0) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Press(
              onTap: () => setState(() => _open = !_open),
              builder: (context, state) => Text(
                _open ? 'Show fewer' : 'Show $more more',
                style: e.small.tint(e.accent),
              ),
            ),
          ),
        ],
      ],
    );
  }

  Widget _card(HealthRow row) {
    final status = switch (row.tone) {
      HealthTone.stopped => Status.failed,
      HealthTone.warning => Status.needsYou,
      HealthTone.note => Status.idle,
    };
    final onPause = widget.onPause;
    final onOpenHostUpdate = widget.onOpenHostUpdate;
    final onOpenItem = widget.onOpenItem;
    final command = row.command;
    return AlertCard(
      title: row.title,
      detail: row.detail,
      status: status,
      age: row.age,
      command: command,
      actions: [
        if (command != null)
          Btn(
            'Copy command',
            onTap: () =>
                unawaited(Clipboard.setData(ClipboardData(text: command))),
          ),
        if (row.pause != null && onPause != null)
          Btn('Pause running work now', onTap: () => onPause(row.pause!)),
        if (row.host != null && onOpenHostUpdate != null)
          Btn('See the update', onTap: () => onOpenHostUpdate(row.host!)),
        if (onOpenItem != null)
          for (final item in row.items)
            Btn(item.title, onTap: () => onOpenItem(item.host, item.id)),
      ],
    );
  }
}

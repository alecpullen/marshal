/// The top of a held item's page (factory hold D18): who has it, why, since
/// when, until when, what has been pushed, and what can be done about it.
library;

import 'dart:async';

import '../../model/age.dart';
import '../../model/factory_hold.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';
import 'hold_sheets.dart';

class HoldBlock extends StatelessWidget {
  const HoldBlock({
    super.key,
    required this.hold,
    required this.now,
    this.commands,
    this.onRetryCaller,
  });

  final HoldView hold;
  final DateTime now;

  /// Sends the hold commands. Null draws the facts and no actions.
  final HoldCommands? commands;

  /// Asks again who is reading, after that read failed.
  final VoidCallback? onRetryCaller;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final since = hold.since;
    final until = hold.until;
    final commands = this.commands;
    final muted = e.small.tint(e.muted);
    final overdue = hold.overdueWords(now);
    // What the block says beside its buttons, so a disabled one is explained
    // in words and not by being grey.
    final said = <String>[
      if (hold.taking)
        hold.wait.isEmpty
            ? 'The running step is finishing. Do not push until it has.'
            : '${hold.wait}.',
      if (hold.callerState == CallerState.loading) 'Reading who you are\u2026',
      if (hold.callerState == CallerState.failed) 'The Studio could not read who you are, so it offers what anyone may do.',
      if (hold.callerState == CallerState.known && !hold.mine && !hold.unnamed)
        'Only ${hold.holder} can act on this item. Take it over to act on it.',
      if (hold.mine)
        'Release it first to retry or approve: that would start the factory.',
      if (hold.unnamed) ...[namesOffWords, turnNamesOnWords],
    ];
    AskAction action(
      String label,
      String kind,
      HoldAsk ask, {
      bool primary = false,
    }) {
      final note = hold.holdNote(kind);
      return AskAction(
        label,
        primary: primary && note == null,
        note: note,
        onTap: note != null || commands == null
            ? null
            : () => unawaited(
                showHoldSheet(context, ask, [commands], now: () => now),
              ),
      );
    }

    return WhyBlock(
      status: Status.idle,
      heading: hold.heading,
      sentence: hold.reason,
      excerpt: hold.mine && !hold.taking && hold.checkout.isNotEmpty
          ? hold.checkout
          : null,
      detail: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          PropertyList(
            labelWidth: Sizes.phonePropertyLabel,
            properties: [
              if (since != null)
                Property(
                  'Since',
                  '${relativeAge(since, now)} ago, ${exactTimeLabel(since)}',
                ),
              Property(
                'Until',
                until == null
                    ? hold.untilWords(now)
                    : '${hold.untilWords(now)}, ${exactTimeLabel(until)}',
              ),
              Property('Pushed', hold.pushedWords(now)),
              if (hold.branch.isNotEmpty)
                Property('Branch', hold.branch, mono: true),
              if (hold.prNumber > 0) Property('PR', '#${hold.prNumber}'),
            ],
          ),
          if (overdue != null) ...[
            const SizedBox(height: Space.s12),
            Text(overdue, style: e.bodyStrong),
          ],
        ],
      ),
      actions: [
        if (commands != null) ...[
          action(
            releaseLabel,
            'release_hold',
            HoldAsk.release,
            primary: hold.mine,
          ),
          action(extendLabel, 'extend_hold', HoldAsk.extend),
          if (!hold.mine) action(takeOverLabel, 'take_over', HoldAsk.takeOver),
        ],
      ],
      footer: said.isEmpty
          ? null
          : Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                for (final line in said) Text(line, style: muted),
                if (hold.callerState == CallerState.failed &&
                    onRetryCaller != null) ...[
                  const SizedBox(height: Space.s8),
                  Btn('Read it again', onTap: onRetryCaller),
                ],
              ],
            ),
    );
  }
}

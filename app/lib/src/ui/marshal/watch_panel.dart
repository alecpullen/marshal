import 'dart:async';

import '../../model/age.dart';
import '../../model/marshal_watch_model.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';

/// What Marshal is watching, beside its conversation (marshal-always-on D16):
/// what needs the person, what it follows until it is done, and what it did on
/// its own. A section with nothing in it is not drawn, and nothing here counts
/// what Work or Now already counts except the one factory row.
class WatchPanel extends StatefulWidget {
  const WatchPanel({
    super.key,
    required this.watch,
    required this.now,
    this.onJumpToDecision,
    this.onOpenItem,
    this.onOpenNow,
    this.initiallyOpen,
  });

  final MarshalWatchModel watch;
  final DateTime now;

  /// Goes to a decision's card in the conversation.
  final void Function(String decisionId)? onJumpToDecision;

  final void Function(String itemId)? onOpenItem;

  /// Opens Now, for the asks that are not Marshal's.
  final VoidCallback? onOpenNow;

  /// The commitment that starts open, by its id. Null opens none.
  final String? initiallyOpen;

  @override
  State<WatchPanel> createState() => _WatchPanelState();
}

class _WatchPanelState extends State<WatchPanel> {
  /// The commitment whose goal and items are open, one at a time.
  late String? _open = widget.initiallyOpen;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: widget.watch,
    builder: (context, _) => _sections(context),
  );

  Widget _sections(BuildContext context) {
    final e = Ember.of(context);
    final watch = widget.watch;
    final decisions = watch.openDecisions;
    final commitments = watch.commitments;
    final actions = watch.actions;
    final others = watch.othersInNow;
    final sections = <Widget>[
      if (decisions.isNotEmpty)
        _section('Needs your call', [
          for (final decision in decisions)
            WorkRow(
              form: WorkRowForm.narrow,
              status: Status.needsYou,
              // What it recommends, then the question: the row is a way to
              // the card, where the reasons are.
              title: decision.recommended?.label ?? 'Decision',
              sentence: decision.question,
              age: relativeAge(decision.createdAt, widget.now),
              ageTip: exactTimeLabel(decision.createdAt),
              onTap: widget.onJumpToDecision == null
                  ? null
                  : () => widget.onJumpToDecision!(decision.id),
            ),
          if (others > 0)
            _link(
              others == 1
                  ? '1 more needs you in Now'
                  : '$others more need you in Now',
              widget.onOpenNow,
            ),
        ]),
      if (commitments.isNotEmpty)
        _section('Watching', [
          for (final commitment in commitments)
            _commitment(context, commitment),
        ]),
      if (actions.isNotEmpty)
        _section('Did on its own', [
          for (final action in actions.take(MarshalWatchModel.recentActions))
            MarshalActionRow(
              action: action,
              now: widget.now,
              onOpenItem: widget.onOpenItem,
            ),
          if (actions.length > MarshalWatchModel.recentActions)
            _link('All actions', () => _showAll(context)),
        ]),
    ];
    return SingleChildScrollView(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s12,
        vertical: Space.s20,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final (index, section) in sections.indexed) ...[
            if (index > 0) const SizedBox(height: Space.s24),
            section,
          ],
          if (watch.isFirstUse) ...[
            const SizedBox(height: Space.s24),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: Space.s12),
              child: Text(
                'Anything you ask me to follow appears here, with what it is '
                'waiting on.',
                style: e.small.tint(e.muted),
              ),
            ),
          ],
        ],
      ),
    );
  }

  Widget _section(String label, List<Widget> rows) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      Padding(
        padding: const EdgeInsets.fromLTRB(Space.s12, 0, Space.s12, Space.s4),
        child: Label(label),
      ),
      ...rows,
    ],
  );

  Widget _link(String text, VoidCallback? onTap) => Padding(
    padding: const EdgeInsets.fromLTRB(
      Space.s12 + Space.s16,
      Space.s4,
      Space.s12,
      0,
    ),
    child: Align(
      alignment: Alignment.centerLeft,
      child: Btn(text, onTap: onTap),
    ),
  );

  Widget _commitment(BuildContext context, MarshalCommitmentView c) {
    final since = c.since;
    final expandable = !c.isFactory;
    final open = expandable && _open == c.id;
    final motion = Motion.of(context, Motion.base);
    final detail = open
        ? _detail(context, c)
        : const SizedBox(width: double.infinity);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Semantics(
          expanded: expandable ? open : null,
          child: WorkRow(
            form: WorkRowForm.narrow,
            status: switch (c.tone) {
              MarshalWatchTone.needsYou => Status.needsYou,
              MarshalWatchTone.moving => Status.running,
              MarshalWatchTone.waiting => Status.idle,
            },
            statusTip: switch (c.tone) {
              MarshalWatchTone.needsYou => 'Needs you',
              MarshalWatchTone.moving => 'Work is running',
              MarshalWatchTone.waiting => 'Waiting',
            },
            title: c.title,
            sentence: c.sentence,
            age: since == null ? '' : relativeAge(since, widget.now),
            ageTip: since == null ? null : exactTimeLabel(since),
            onTap: !expandable
                ? null
                : () => setState(() => _open = open ? null : c.id),
          ),
        ),
        // An animated size of no length asks for a layout during one, so under
        // Reduce Motion the detail is simply there.
        if (motion == Duration.zero)
          detail
        else
          AnimatedSize(
            duration: motion,
            curve: Motion.curve,
            alignment: Alignment.topCenter,
            child: detail,
          ),
      ],
    );
  }

  Widget _detail(BuildContext context, MarshalCommitmentView c) {
    final e = Ember.of(context);
    final watch = widget.watch;
    final open = widget.onOpenItem;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final failure = c.failure;
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s12 + Space.s16,
        0,
        Space.s12,
        Space.s12,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          PropertyList(
            labelWidth: Sizes.touch,
            properties: [
              if (c.goal.isNotEmpty) Property('Goal', c.goal),
              if (c.next.isNotEmpty && c.next != c.sentence)
                Property('Next', c.next),
              if (!narrow)
                for (final (index, item) in c.itemIds.indexed)
                  Property(
                    index == 0 ? 'Items' : '',
                    watch.nameOf(item),
                    onTap: open == null ? null : () => open(item),
                  ),
            ],
          ),
          // On a phone each item is a control of its own, tall enough to press.
          if (narrow && c.itemIds.isNotEmpty) const SizedBox(height: Space.s8),
          if (narrow)
            for (final item in c.itemIds)
              Align(
                alignment: Alignment.centerLeft,
                child: Btn(
                  watch.nameOf(item),
                  icon: Glyphs.arrow_right,
                  onTap: open == null ? null : () => open(item),
                ),
              ),
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              c.dropping ? 'Stopping…' : 'Stop watching',
              onTap: c.dropping || watch.blocked != null
                  ? null
                  : () => unawaited(watch.dropCommitment(c.id)),
            ),
          ),
          if (failure != null) ...[
            const SizedBox(height: Space.s6),
            Text(failure, style: e.small.tint(e.err)),
          ],
        ],
      ),
    );
  }

  void _showAll(BuildContext context) => unawaited(
    Sheet.showLive<void>(
      context,
      listenable: widget.watch,
      build: (context) => Sheet(
        title: 'What Marshal did on its own',
        maxWidth: Layout.palette,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final action in widget.watch.actions)
              MarshalActionRow(action: action, now: widget.now),
          ],
        ),
      ),
    ),
  );
}

/// One thing Marshal did, and why.
class MarshalActionRow extends StatelessWidget {
  const MarshalActionRow({
    super.key,
    required this.action,
    required this.now,
    this.onOpenItem,
  });

  final MarshalActionView action;
  final DateTime now;
  final void Function(String itemId)? onOpenItem;

  @override
  Widget build(BuildContext context) {
    final open = onOpenItem;
    return WorkRow(
      form: WorkRowForm.narrow,
      status: Status.ready,
      statusTip: 'Done',
      title: action.title,
      sentence: action.reason,
      age: relativeAge(action.at, now),
      ageTip: exactTimeLabel(action.at),
      onTap: open == null || action.itemId.isEmpty
          ? null
          : () => open(action.itemId),
    );
  }
}

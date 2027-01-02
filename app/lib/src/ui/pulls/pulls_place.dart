import 'dart:async';

import '../../model/pulls_model.dart';
import '../kit/kit.dart';
import 'pull_facts.dart';

/// The Pull requests place (F5 decision 10): every open pull request Marshal
/// produced, grouped by what its checks say, in the spec's order — ready for
/// review, checks failing, being fixed, in progress, checks unavailable.
///
/// It draws the groups it is given and asks its host for a card's actions; it
/// never fetches (design-system.md §5). An empty group is not drawn: a heading
/// with nothing under it says nothing.
class PullsPlace extends StatelessWidget {
  const PullsPlace({
    super.key,
    required this.groups,
    required this.now,
    this.actionsFor,
    this.canDiscuss,
    this.onDiscuss,
    this.state,
    this.onRetry,
  });

  /// The views by group, in [PullGroup] order.
  final Map<PullGroup, List<PullView>> groups;

  /// What a relative age is measured against.
  final DateTime now;

  /// What each card's buttons do. Null draws them disabled, which is how the
  /// enforcement tests pump the place without a bridge.
  final PrActions Function(BuildContext context, PullView pull)? actionsFor;

  /// Whether the session may read a pull request's source (supervisor design
  /// D3/D4): *Discuss with Marshal* is offered only for a readable source.
  /// Null leaves [onDiscuss] to decide without a further read.
  final Future<bool> Function(PullView pull)? canDiscuss;

  /// What *Discuss with Marshal* does: opens the conversation with the pull
  /// request as a reference and sends nothing. Null draws no control.
  final void Function(BuildContext context, PullView pull)? onDiscuss;

  /// The fleet's data state, when it is not ready (§7).
  final StateKind? state;

  /// Reads the fleet again, for the one action a state offers.
  final VoidCallback? onRetry;

  /// What each group is called (decision 10's own words).
  static const labels = {
    PullGroup.ready: 'Ready for review',
    PullGroup.failing: 'Checks failing',
    PullGroup.beingFixed: 'Being fixed by a worker',
    PullGroup.inProgress: 'In progress',
    PullGroup.unavailable: 'Checks unavailable',
  };

  /// The views of one group, empty when the model holds none.
  List<PullView> _in(PullGroup group) => groups[group] ?? const [];

  /// Whether the model holds no pull request at all.
  bool get _isEmpty => PullGroup.values.every((group) => _in(group).isEmpty);

  @override
  Widget build(BuildContext context) {
    final state = this.state;
    if (state != null && state != StateKind.stale) {
      return PageBody(
        title: 'Pull requests',
        large: MediaQuery.sizeOf(context).width < Layout.narrow,
        children: [_stateMessage(state)],
      );
    }
    return PageBody(
      title: 'Pull requests',
      large: MediaQuery.sizeOf(context).width < Layout.narrow,
      subtitle: _subtitle(),
      width: PageWidth.list,
      children: [
        if (state == StateKind.stale) ...[
          StateMessage.stale(
            age: 'now',
            detail: 'The fleet has not answered; this is what it last said.',
          ),
          const SizedBox(height: Space.s16),
        ],
        if (_isEmpty)
          _empty()
        else
          MotionColumn(
            still: state == StateKind.stale,
            items: [
              for (final group in PullGroup.values)
                if (_in(group).isNotEmpty) _group(context, group),
            ],
          ),
      ],
    );
  }

  /// One group under its label and count.
  MotionGroup _group(BuildContext context, PullGroup group) {
    final views = _in(group);
    return MotionGroup(
      group,
      heading: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Label(labels[group]!, count: views.length),
          const SizedBox(height: Space.s8),
        ],
      ),
      footer: const SizedBox(height: Space.s8),
      items: [
        for (final view in views)
          MotionRow(
            (view.host, view.record.id),
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s12),
              child: _DiscussAction(
                pull: view,
                facts: pullFactsOf(view, now: now),
                actions: actionsFor?.call(context, view) ?? const PrActions(),
                canDiscuss: canDiscuss,
                onDiscuss: onDiscuss,
              ),
            ),
          ),
      ],
    );
  }

  Widget _empty() => StateMessage.empty(
    message:
        'No open pull request yet: one appears here once an agent, a work '
        'item or an automation ships one.',
    action: StateAction('Read the fleet again', onTap: onRetry ?? () {}),
  );

  /// How much is where, in the design system's words. A group with none is
  /// left out, so the line is what is true rather than a template.
  String _subtitle() {
    final parts = [
      if (_in(PullGroup.ready).isNotEmpty)
        '${_in(PullGroup.ready).length} ready for review',
      if (_in(PullGroup.failing).isNotEmpty)
        '${_in(PullGroup.failing).length} with failing checks',
      if (_in(PullGroup.beingFixed).isNotEmpty)
        '${_in(PullGroup.beingFixed).length} being fixed',
      if (_in(PullGroup.inProgress).isNotEmpty)
        '${_in(PullGroup.inProgress).length} in progress',
      if (_in(PullGroup.unavailable).isNotEmpty)
        '${_in(PullGroup.unavailable).length} with checks unavailable',
    ];
    return parts.isEmpty ? 'No open pull requests' : parts.join(' · ');
  }

  Widget _stateMessage(StateKind state) {
    final retry = StateAction('Read the fleet again', onTap: onRetry ?? () {});
    return switch (state) {
      StateKind.loading => const StateMessage.loading(
        shape: LoadingShape.rows,
        lines: 4,
      ),
      StateKind.empty => StateMessage.empty(
        message:
            'No open pull request yet: one appears here once an agent, a work '
            'item or an automation ships one.',
        action: retry,
      ),
      StateKind.error => StateMessage.error(
        message: 'The pull requests could not be read.',
        retry: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.unavailable => StateMessage.unavailable(
        host: 'The daemon',
        lastSeen: '4m',
        action: retry,
      ),
      StateKind.stale => const StateMessage.stale(age: '4m'),
      StateKind.planned => const StateMessage.planned(
        name: 'Pull requests',
        note: 'Not built yet',
      ),
    };
  }
}

/// A pull request's card with *Discuss with Marshal* inside it (supervisor
/// design D3): offered only once the session's read on the pull request's
/// source is known, so a source that cannot be read offers no control.
///
/// It sends nothing by opening the conversation: the reference is context,
/// never consent.
class _DiscussAction extends StatefulWidget {
  const _DiscussAction({
    required this.pull,
    required this.facts,
    required this.actions,
    this.canDiscuss,
    this.onDiscuss,
  });

  final PullView pull;
  final PullRequestFacts facts;
  final PrActions actions;
  final Future<bool> Function(PullView pull)? canDiscuss;
  final void Function(BuildContext context, PullView pull)? onDiscuss;

  @override
  State<_DiscussAction> createState() => _DiscussActionState();
}

class _DiscussActionState extends State<_DiscussAction> {
  bool _readable = false;

  @override
  void initState() {
    super.initState();
    _ask();
  }

  @override
  void didUpdateWidget(_DiscussAction old) {
    super.didUpdateWidget(old);
    if (old.pull.id != widget.pull.id ||
        old.canDiscuss != widget.canDiscuss ||
        old.onDiscuss != widget.onDiscuss) {
      _ask();
    }
  }

  void _ask() {
    final onDiscuss = widget.onDiscuss;
    final canDiscuss = widget.canDiscuss;
    final id = widget.pull.id;
    if (onDiscuss == null) {
      _readable = false;
      return;
    }
    if (canDiscuss == null) {
      _readable = true;
      return;
    }
    _readable = false;
    unawaited(
      canDiscuss(widget.pull).then(
        (allowed) {
          if (!mounted || widget.pull.id != id) return;
          setState(() => _readable = allowed);
        },
        onError: (Object _) {
          if (!mounted || widget.pull.id != id) return;
          setState(() => _readable = false);
        },
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final onDiscuss = widget.onDiscuss;
    final actions = _readable && onDiscuss != null
        ? _withDiscuss(widget.actions, () => onDiscuss(context, widget.pull))
        : widget.actions;
    return PrCard(pull: widget.facts, actions: actions);
  }

  static PrActions _withDiscuss(PrActions a, VoidCallback discuss) => PrActions(
    review: a.review,
    merge: a.merge,
    mergeNote: a.mergeNote,
    mergeFirst: a.mergeFirst,
    openOnForge: a.openOnForge,
    fix: a.fix,
    fixChoices: a.fixChoices,
    fullLog: a.fullLog,
    watch: a.watch,
    stop: a.stop,
    openSource: a.openSource,
    discuss: discuss,
  );
}
